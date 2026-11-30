/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sig

import (
	"context"
	"fmt"
	"reflect"
	"runtime/debug"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

type Verifier = driver.Verifier

type Signer = driver.Signer

type VerifierEntry struct {
	Verifier   driver.Verifier
	DebugStack []byte
}

type SignerEntry = driver.SignerEntry

type Service struct {
	deserializer Deserializer
	signerKVS    dbdriver.SignerInfoStore
	auditInfoKVS dbdriver.AuditInfoStore

	mutex     sync.RWMutex
	signers   map[string]SignerEntry
	verifiers map[string]VerifierEntry
}

func NewService(deserializer Deserializer, auditInfoKVS dbdriver.AuditInfoStore, signerKVS dbdriver.SignerInfoStore) *Service {
	return &Service{
		signerKVS:    signerKVS,
		auditInfoKVS: auditInfoKVS,
		signers:      map[string]SignerEntry{},
		verifiers:    map[string]VerifierEntry{},
		deserializer: deserializer,
	}
}

func GetService(sp services.Provider) (*Service, error) {
	s, err := sp.GetService(reflect.TypeFor[*Service]())
	if err != nil {
		return nil, err
	}
	svc, ok := s.(*Service)
	if !ok {
		return nil, errors.Errorf("unexpected service type [%T] for sig service", s)
	}
	return svc, nil
}

func (o *Service) RegisterSigner(ctx context.Context, identity view.Identity, signer driver.Signer, verifier driver.Verifier) error {
	if signer == nil {
		return errors.New("invalid signer, expected a valid instance")
	}

	// check existence with a read lock
	idHash := identity.UniqueID()
	o.mutex.RLock()
	s, ok := o.signers[idHash]
	o.mutex.RUnlock()
	if ok {
		logger.DebugfContext(ctx, "another signer bound to [%s]:[%s][%s] from [%s]", identity, logging.Identifier(s), logging.Identifier(signer), string(s.DebugStack))
		return nil
	}

	// write lock
	o.mutex.Lock()

	// check again
	s, ok = o.signers[idHash]
	if ok {
		o.mutex.Unlock()
		logger.DebugfContext(ctx, "another signer bound to [%s]:[%s][%s] from [%s]", identity, logging.Identifier(s), logging.Identifier(signer), string(s.DebugStack))
		return nil
	}

	entry := SignerEntry{Signer: signer}
	if logger.IsEnabledFor(logging.DebugLevel) {
		entry.DebugStack = debug.Stack()
	}
	o.signers[idHash] = entry
	o.mutex.Unlock()

	if o.signerKVS != nil {
		if err := o.signerKVS.PutSigner(ctx, identity); err != nil {
			o.deleteSigner(idHash)
			return errors.Wrap(err, "failed to store entry in kvs for the passed signer")
		}
	}

	if verifier != nil {
		if err := o.RegisterVerifier(identity, verifier); err != nil {
			o.deleteSigner(idHash)
			return err
		}
	}
	logger.DebugfContext(ctx, "signer for [%s][%s] registered, no verifier passed", idHash, logging.Identifier(signer))
	return nil
}

func (o *Service) RegisterVerifier(identity view.Identity, verifier driver.Verifier) error {
	if verifier == nil {
		return errors.New("invalid verifier, expected a valid instance")
	}

	// check existence with a read lock
	idHash := identity.UniqueID()
	o.mutex.RLock()
	v, ok := o.verifiers[idHash]
	o.mutex.RUnlock()
	if ok {
		logger.Warnf("another verifier bound to [%s]:[%s][%s] from [%s]", idHash, logging.Identifier(v), logging.Identifier(verifier), string(v.DebugStack))
		return nil
	}

	// write lock
	o.mutex.Lock()

	// check again
	v, ok = o.verifiers[idHash]
	if ok {
		o.mutex.Unlock()
		logger.Warnf("another verifier bound to [%s]:[%s][%s] from [%s]", idHash, logging.Identifier(v), logging.Identifier(verifier), string(v.DebugStack))
		return nil
	}

	entry := VerifierEntry{Verifier: verifier}
	if logger.IsEnabledFor(logging.DebugLevel) {
		entry.DebugStack = debug.Stack()
	}
	o.verifiers[idHash] = entry
	o.mutex.Unlock()

	logger.Debugf("register verifier to [%s]:[%s]", idHash, logging.Identifier(verifier))

	return nil
}

func (o *Service) RegisterAuditInfo(ctx context.Context, identity view.Identity, info []byte) error {
	return o.auditInfoKVS.PutAuditInfo(ctx, identity, info)
}

func (o *Service) GetAuditInfo(ctx context.Context, identity view.Identity) ([]byte, error) {
	return o.auditInfoKVS.GetAuditInfo(ctx, identity)
}

func (o *Service) IsMe(ctx context.Context, identity view.Identity) bool {
	return len(o.AreMe(ctx, identity)) > 0
}

func (o *Service) AreMe(ctx context.Context, identities ...view.Identity) []string {
	result := sets.New[string]()
	notFound := make([]view.Identity, 0)
	// check local cache
	o.mutex.RLock()
	for _, id := range identities {
		if _, ok := o.signers[id.UniqueID()]; ok {
			result.Add(id.UniqueID())
		} else {
			notFound = append(notFound, id)
		}
	}
	o.mutex.RUnlock()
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

func (o *Service) GetSigner(identity view.Identity) (driver.Signer, error) {
	idHash := identity.UniqueID()
	logger.Debugf("get signer for [%s]", idHash)
	o.mutex.RLock()
	entry, ok := o.signers[idHash]
	o.mutex.RUnlock()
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
		newEntry := SignerEntry{Signer: signer}
		if logger.IsEnabledFor(logging.DebugLevel) {
			newEntry.DebugStack = debug.Stack()
		}

		// write lock
		o.mutex.Lock()

		// check again
		entry, ok = o.signers[idHash]
		if ok {
			// found
			o.mutex.Unlock()
		} else {
			// not found
			o.signers[idHash] = newEntry
			entry = newEntry
			o.mutex.Unlock()
		}
	} else {
		logger.Debugf("signer for [%s] found", idHash)
	}
	return entry.Signer, nil
}

// GetVerifier returns the verifier for identity, deserializing it if none is
// registered or cached, and caches the result. Cached verifiers are never
// evicted, so for identities chosen by a remote party prefer LookupVerifier.
func (o *Service) GetVerifier(identity view.Identity) (driver.Verifier, error) {
	idHash := identity.UniqueID()
	if v, ok := o.cachedVerifier(idHash); ok {
		return v, nil
	}
	verifier, err := o.deserializeVerifier(identity)
	if err != nil {
		return nil, err
	}

	newEntry := VerifierEntry{Verifier: verifier}
	if logger.IsEnabledFor(logging.DebugLevel) {
		newEntry.DebugStack = debug.Stack()
	}
	logger.Debugf("add deserialized verifier for [%s]:[%s]", idHash, logging.Identifier(verifier))
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if entry, ok := o.verifiers[idHash]; ok {
		return entry.Verifier, nil
	}
	o.verifiers[idHash] = newEntry
	return verifier, nil
}

// LookupVerifier returns the verifier registered or cached for identity, or
// else deserializes one without caching it. It is meant for identities chosen
// by a remote party, which must not grow the cache before they are verified.
//
// Neither LookupVerifier nor GetVerifier checks that identity belongs to a
// known party: the x509 deserializer accepts any PEM-encoded ECDSA public key
// or certificate, so a verified signature shows only that the signer holds the
// key for identity. Check an identity a remote party chose against the parties
// expected, for example with endpoint.Service.IsBoundTo, before trusting it.
func (o *Service) LookupVerifier(identity view.Identity) (driver.Verifier, error) {
	if v, ok := o.cachedVerifier(identity.UniqueID()); ok {
		return v, nil
	}
	return o.deserializeVerifier(identity)
}

func (o *Service) cachedVerifier(idHash string) (driver.Verifier, bool) {
	o.mutex.RLock()
	defer o.mutex.RUnlock()
	entry, ok := o.verifiers[idHash]
	return entry.Verifier, ok
}

func (o *Service) deserializeVerifier(identity view.Identity) (driver.Verifier, error) {
	if o.deserializer == nil {
		return nil, errors.Errorf("cannot find verifier for [%s], no deserializer set", identity)
	}
	verifier, err := o.deserializer.DeserializeVerifier(identity)
	if err != nil {
		return nil, errors.Wrapf(err, "failed deserializing identity for verifier %v", identity)
	}
	return verifier, nil
}

func (o *Service) GetSigningIdentity(identity view.Identity) (driver.SigningIdentity, error) {
	signer, err := o.GetSigner(identity)
	if err != nil {
		return nil, err
	}

	if signingIdentity, ok := signer.(driver.SigningIdentity); ok {
		return signingIdentity, nil
	}

	return &si{
		id:        identity,
		signer:    signer,
		verifiers: o,
	}, nil
}

func (o *Service) deleteSigner(id string) {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	delete(o.signers, id)
}

type si struct {
	id        view.Identity
	signer    driver.Signer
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

func (s *si) GetPublicVersion() driver.VerifyingIdentity {
	return s
}

func (s *si) Sign(bytes []byte) ([]byte, error) {
	return s.signer.Sign(bytes)
}

func (s *si) Serialize() ([]byte, error) {
	return s.id, nil
}
