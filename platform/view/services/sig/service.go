/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package sig provides the signature service: it keeps the signers and verifiers registered
// for identities and deserializes identities into verifiers. NewSigner and NewVerifier build
// an ECDSA or ML-DSA signer and verifier from a PEM private key or a public key.
package sig

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/cache"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type signerEntry struct {
	Signer     view.Signer
	DebugStack []byte
}

type verifierEntry struct {
	Verifier   view.Verifier
	DebugStack []byte
}

// DefaultCacheSize is the number of signers, and the number of verifiers, a [Service] keeps
// in its bounded caches unless [WithCacheSize] sets another.
const DefaultCacheSize = 10000

// Service is the signature service: it keeps the signers, verifiers and audit info registered
// for identities, and deserializes an identity it holds no signer or verifier for.
//
// It keeps the signers registered with [Service.RegisterSigner] and the verifiers registered
// with [Service.RegisterVerifier] or with such a signer for as long as it lives. The signers
// registered with [Service.RegisterEphemeralSigner], with their verifiers, and the signers and
// verifiers it deserializes, it keeps in bounded caches: it rebuilds an evicted one with the
// deserializer when it is needed again.
type Service struct {
	deserializer driver.SigDeserializer
	signerKVS    vstore.SignerInfoStore
	auditInfoKVS vstore.AuditInfoStore

	mutex     sync.RWMutex
	signers   map[string]signerEntry
	verifiers map[string]verifierEntry

	cachedSigners   cache.Map[string, signerEntry]
	cachedVerifiers cache.Map[string, verifierEntry]
}

// Option configures a [Service].
type Option func(*options)

type options struct {
	cacheSize int
}

// WithCacheSize bounds the signers, and the verifiers, the service keeps in its caches to size
// each. A size below 1 keeps [DefaultCacheSize].
func WithCacheSize(size int) Option {
	return func(o *options) {
		if size >= 1 {
			o.cacheSize = size
		}
	}
}

// NewService returns a Service that deserializes identities with deserializer, keeps audit
// info in auditInfoKVS and records the identities it binds signers to in signerKVS, which may
// be nil.
func NewService(deserializer driver.SigDeserializer, auditInfoKVS vstore.AuditInfoStore, signerKVS vstore.SignerInfoStore, opts ...Option) *Service {
	o := options{cacheSize: DefaultCacheSize}
	for _, opt := range opts {
		opt(&o)
	}
	// A tenth of the cache is freed per eviction scan, so the scan runs rarely.
	buffer := max(o.cacheSize/10, 1)
	return &Service{
		signerKVS:       signerKVS,
		auditInfoKVS:    auditInfoKVS,
		signers:         map[string]signerEntry{},
		verifiers:       map[string]verifierEntry{},
		cachedSigners:   cache.NewSecondChanceCache[string, signerEntry](o.cacheSize, buffer, nil),
		cachedVerifiers: cache.NewSecondChanceCache[string, verifierEntry](o.cacheSize, buffer, nil),
		deserializer:    deserializer,
	}
}

// GetService returns the [Service] registered in sp, or an error if there is none.
func GetService(sp view.ServiceProvider) (*Service, error) {
	return lookup.Get[*Service](sp)
}

// RegisterSigner binds signer, and verifier if it is not nil, to identity for as long as the
// service lives, and records identity in the signer store. Use it for a signer no
// deserializer can rebuild, such as an x509 one; see [Service.RegisterEphemeralSigner] for one
// a deserializer can. If a signer is already bound to identity, it keeps that one, registers
// no verifier and returns nil. It returns an error if signer is nil or the signer store fails,
// in which case signer is not bound.
func (o *Service) RegisterSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier) error {
	return o.bindSigner(ctx, identity, signer, verifier, false)
}

// RegisterEphemeralSigner is [Service.RegisterSigner] for a signer the service's deserializer
// can rebuild from identity, such as an idemix pseudonym's: the service keeps signer and
// verifier in its bounded caches, and rebuilds them with the deserializer once evicted.
// After the eviction, [Service.IsMe] finds identity in the signer store, if [NewService] was
// given one; without a store, IsMe reports identity again only once [Service.GetSigner] has
// rebuilt its signer. A signer the deserializer cannot rebuild, such as one that exists only
// in memory, is lost once evicted: register it with [Service.RegisterSigner].
func (o *Service) RegisterEphemeralSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier) error {
	return o.bindSigner(ctx, identity, signer, verifier, true)
}

func (o *Service) bindSigner(ctx context.Context, identity view.Identity, signer view.Signer, verifier view.Verifier, ephemeral bool) error {
	if signer == nil {
		return errors.New("invalid signer, expected a valid instance")
	}

	idHash := identity.UniqueID()
	entry := signerEntry{Signer: signer}
	if logger.IsEnabledFor(logging.DebugLevel) {
		entry.DebugStack = debug.Stack()
	}
	if s, found := o.putSignerIfAbsent(idHash, entry, ephemeral); found {
		logger.DebugfContext(ctx, "another signer bound to [%s]:[%s][%s] from [%s]", identity, logging.Identifier(s), logging.Identifier(signer), string(s.DebugStack))
		return nil
	}

	if o.signerKVS != nil {
		if err := o.signerKVS.PutSigner(ctx, identity); err != nil {
			o.deleteSigner(idHash)
			return errors.Wrap(err, "failed to store entry in kvs for the passed signer")
		}
	}

	if verifier != nil {
		if err := o.bindVerifier(identity, verifier, ephemeral); err != nil {
			o.deleteSigner(idHash)
			return err
		}
	}
	logger.DebugfContext(ctx, "signer for [%s][%s] registered, with verifier: %t, ephemeral: %t", idHash, logging.Identifier(signer), verifier != nil, ephemeral)
	return nil
}

// RegisterVerifier binds verifier to identity for as long as the service lives, unless a
// verifier is already bound to it, in which case it keeps that one and returns nil. It returns
// an error if verifier is nil.
func (o *Service) RegisterVerifier(identity view.Identity, verifier view.Verifier) error {
	return o.bindVerifier(identity, verifier, false)
}

func (o *Service) bindVerifier(identity view.Identity, verifier view.Verifier, ephemeral bool) error {
	if verifier == nil {
		return errors.New("invalid verifier, expected a valid instance")
	}

	idHash := identity.UniqueID()
	entry := verifierEntry{Verifier: verifier}
	if logger.IsEnabledFor(logging.DebugLevel) {
		entry.DebugStack = debug.Stack()
	}
	if v, found := o.putVerifierIfAbsent(idHash, entry, ephemeral); found {
		logger.Warnf("another verifier bound to [%s]:[%s][%s] from [%s]", idHash, logging.Identifier(v), logging.Identifier(verifier), string(v.DebugStack))
		return nil
	}

	logger.Debugf("register verifier to [%s]:[%s]", idHash, logging.Identifier(verifier))

	return nil
}

// RegisterAuditInfo stores info as the audit info of identity.
func (o *Service) RegisterAuditInfo(ctx context.Context, identity view.Identity, info []byte) error {
	return o.auditInfoKVS.PutAuditInfo(ctx, identity, info)
}

// GetAuditInfo returns the audit info stored for identity.
func (o *Service) GetAuditInfo(ctx context.Context, identity view.Identity) ([]byte, error) {
	return o.auditInfoKVS.GetAuditInfo(ctx, identity)
}

// IsMe reports whether a signer is bound to identity, see [Service.AreMe].
func (o *Service) IsMe(ctx context.Context, identity view.Identity) bool {
	return len(o.AreMe(ctx, identity)) > 0
}

// AreMe returns the unique IDs of those identities a signer is bound to, in this process or
// in the signer store, in no particular order. If the signer store fails, the identities only
// it could confirm are left out.
func (o *Service) AreMe(ctx context.Context, identities ...view.Identity) []string {
	result := sets.New[string]()
	notFound := make([]view.Identity, 0)
	for _, id := range identities {
		if _, ok := o.boundSigner(id.UniqueID()); ok {
			result.Add(id.UniqueID())
		} else {
			notFound = append(notFound, id)
		}
	}
	if len(notFound) == 0 || o.signerKVS == nil {
		return result.ToSlice()
	}
	// check kvs

	if existing, err := o.signerKVS.FilterExistingSigners(ctx, notFound...); err != nil {
		logger.Errorf("failed getting existing signers: %v", err)
	} else {
		for _, id := range existing {
			result.Add(id.UniqueID())
		}
	}

	return result.ToSlice()
}

// Info returns a description of id that the deserializer builds from its audit info, or a
// string naming id as unidentified if either step fails.
func (o *Service) Info(ctx context.Context, id view.Identity) string {
	auditInfo, err := o.GetAuditInfo(ctx, id)
	if err != nil {
		logger.DebugfContext(ctx, "failed getting audit info for [%s]", id)
		return fmt.Sprintf("unable to identify identity : [%s][%s]", id.UniqueID(), string(id))
	}
	info, err := o.deserializer.Info(id, auditInfo)
	if err != nil {
		logger.DebugfContext(ctx, "failed getting info for [%s]", id)
		return fmt.Sprintf("unable to identify identity : [%s][%s]", id.UniqueID(), string(id))
	}
	return info
}

// GetSigner returns the signer bound to identity, or else deserializes one and keeps it in the
// bounded cache. It returns an error if no signer is bound and none can be deserialized.
func (o *Service) GetSigner(identity view.Identity) (view.Signer, error) {
	idHash := identity.UniqueID()
	logger.Debugf("get signer for [%s]", idHash)
	entry, ok := o.boundSigner(idHash)
	if !ok {
		logger.Debugf("signer for [%s] not found, try to deserialize", idHash)
		// ask the deserializer
		if o.deserializer == nil {
			return nil, errors.Errorf("cannot find signer for [%s], no deserializer set", identity)
		}
		var err error
		signer, err := o.deserializer.DeserializeSigner(identity)
		if err != nil {
			return nil, errors.Wrapf(err, "failed deserializing identity for signer [%s]", identity)
		}
		newEntry := signerEntry{Signer: signer}
		if logger.IsEnabledFor(logging.DebugLevel) {
			newEntry.DebugStack = debug.Stack()
		}

		entry, _ = o.putSignerIfAbsent(idHash, newEntry, true)
	} else {
		logger.Debugf("signer for [%s] found", idHash)
	}
	return entry.Signer, nil
}

// GetVerifier returns the verifier for identity, deserializing it if none is
// registered or cached, and keeps the result in the bounded cache. A remote
// party can choose identities without limit, each evicting another cached
// verifier, so for identities chosen by a remote party prefer LookupVerifier.
func (o *Service) GetVerifier(identity view.Identity) (view.Verifier, error) {
	idHash := identity.UniqueID()
	if v, ok := o.cachedVerifier(idHash); ok {
		return v, nil
	}
	verifier, err := o.deserializeVerifier(identity)
	if err != nil {
		return nil, err
	}

	newEntry := verifierEntry{Verifier: verifier}
	if logger.IsEnabledFor(logging.DebugLevel) {
		newEntry.DebugStack = debug.Stack()
	}
	logger.Debugf("add deserialized verifier for [%s]:[%s]", idHash, logging.Identifier(verifier))
	entry, _ := o.putVerifierIfAbsent(idHash, newEntry, true)
	return entry.Verifier, nil
}

// LookupVerifier returns the verifier registered or cached for identity, or
// else deserializes one without caching it. It is meant for identities chosen
// by a remote party, which must not grow the cache before they are verified.
//
// Neither LookupVerifier nor GetVerifier checks that identity belongs to a
// known party: the x509 deserializer accepts any PEM-encoded ECDSA or ML-DSA
// public key or certificate, so a verified signature shows only that the signer holds the
// key for identity. Check an identity a remote party chose against the parties
// expected, for example with endpoint.Service.IsBoundTo, before trusting it.
func (o *Service) LookupVerifier(identity view.Identity) (view.Verifier, error) {
	if v, ok := o.cachedVerifier(identity.UniqueID()); ok {
		return v, nil
	}
	return o.deserializeVerifier(identity)
}

func (o *Service) cachedVerifier(idHash string) (view.Verifier, bool) {
	o.mutex.RLock()
	entry, ok := o.verifiers[idHash]
	o.mutex.RUnlock()
	if !ok {
		entry, ok = o.cachedVerifiers.Get(idHash)
	}
	return entry.Verifier, ok
}

// boundSigner returns the signer registered for good under idHash, or else the one cached.
func (o *Service) boundSigner(idHash string) (signerEntry, bool) {
	o.mutex.RLock()
	entry, ok := o.signers[idHash]
	o.mutex.RUnlock()
	if !ok {
		entry, ok = o.cachedSigners.Get(idHash)
	}
	return entry, ok
}

func (o *Service) deserializeVerifier(identity view.Identity) (view.Verifier, error) {
	if o.deserializer == nil {
		return nil, errors.Errorf("cannot find verifier for [%s], no deserializer set", identity)
	}
	verifier, err := o.deserializer.DeserializeVerifier(identity)
	if err != nil {
		return nil, errors.Wrapf(err, "failed deserializing identity for verifier %v", identity)
	}
	return verifier, nil
}

// GetSigningIdentity returns the signer of identity, see [Service.GetSigner], as a
// view.SigningIdentity: the signer itself if it is one, otherwise one that signs with it and
// verifies with the verifier [Service.GetVerifier] returns for identity.
func (o *Service) GetSigningIdentity(identity view.Identity) (view.SigningIdentity, error) {
	signer, err := o.GetSigner(identity)
	if err != nil {
		return nil, err
	}

	if signingIdentity, ok := signer.(view.SigningIdentity); ok {
		return signingIdentity, nil
	}

	return &si{
		id:        identity,
		signer:    signer,
		verifiers: o,
	}, nil
}

// putSignerIfAbsent stores entry under key, in the bounded cache if cached and for good
// otherwise, unless a signer is already bound to key in either. It returns the signer bound to
// key afterwards and whether it was already there.
func (o *Service) putSignerIfAbsent(key string, entry signerEntry, cached bool) (signerEntry, bool) {
	return putIfAbsent(&o.mutex, o.signers, o.cachedSigners, key, entry, cached)
}

// putVerifierIfAbsent is putSignerIfAbsent for verifiers.
func (o *Service) putVerifierIfAbsent(key string, entry verifierEntry, cached bool) (verifierEntry, bool) {
	return putIfAbsent(&o.mutex, o.verifiers, o.cachedVerifiers, key, entry, cached)
}

// putIfAbsent stores entry under key, in c if cached and in m otherwise, unless m or c already
// holds an entry for key; mu guards m, and c guards itself. It returns the entry held for key
// afterwards and whether that entry was already there. Holding mu while it updates c keeps two
// callers from binding different entries to key in m and c.
func putIfAbsent[V any](mu *sync.RWMutex, m map[string]V, c cache.Map[string, V], key string, entry V, cached bool) (V, bool) {
	mu.RLock()
	existing, ok := m[key]
	mu.RUnlock()
	if ok {
		return existing, true
	}
	mu.Lock()
	defer mu.Unlock()
	if existing, ok := m[key]; ok {
		return existing, true
	}
	found := false
	c.Update(key, func(present bool, v V) (bool, V) {
		if present {
			existing, found = v, true
			return true, v
		}
		if cached {
			return true, entry
		}
		return false, v
	})
	if found {
		return existing, true
	}
	if !cached {
		m[key] = entry
	}
	return entry, false
}

func (o *Service) deleteSigner(id string) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	delete(o.signers, id)
	o.cachedSigners.Delete(id)
}

type si struct {
	id        view.Identity
	signer    view.Signer
	verifiers *Service
}

// Verify verifies the signature with the verifier the service resolves for this identity.
func (s *si) Verify(message, signature []byte) error {
	verifier, err := s.verifiers.GetVerifier(s.id)
	if err != nil {
		return errors.Wrapf(err, "failed getting verifier for [%s]", s.id)
	}
	return verifier.Verify(message, signature)
}

func (s *si) GetPublicVersion() view.VerifyingIdentity {
	return s
}

func (s *si) Sign(bytes []byte) ([]byte, error) {
	return s.signer.Sign(bytes)
}

func (s *si) Serialize() ([]byte, error) {
	return s.id, nil
}
