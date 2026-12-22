/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package endpoint keeps the node's view of other parties: their identities, network
// addresses, aliases and public-key IDs, and the bindings between ephemeral and long-term
// identities.
package endpoint

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var logger = logging.MustGetLogger()

// PortName is the type variable for the socket ports
type PortName string

const (
	// ListenPort is the port at which the FSC node might listen for some service
	ListenPort PortName = "Listen"
	// ViewPort is the port on which the View Service Server respond
	ViewPort PortName = "View"
	// P2PPort is the port on which the P2P Communication Layer respond
	P2PPort PortName = "P2P"
)

// ErrNotFound signals that a resolver was not found
var ErrNotFound = errors.New("not found")

// PublicKeyExtractor extracts public keys from identities for PKI operations.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/key_extractor.go -fake-name PublicKeyExtractor . PublicKeyExtractor
type PublicKeyExtractor interface {
	// ExtractPublicKey returns the public key corresponding to the passed identity.
	// Returns nil and an error if the public key cannot be extracted.
	ExtractPublicKey(id view.Identity) (any, error)
}

// PublicKeyIDSynthesizer generates unique identifiers from public keys.
//
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o ../../../../internal/view/mock/id_synth.go -fake-name PublicKeyIDSynthesizer . PublicKeyIDSynthesizer
type PublicKeyIDSynthesizer interface {
	// PublicKeyID generates a unique identifier for the given public key.
	// Returns an error if the key type is unsupported or cannot be processed.
	PublicKeyID(any) ([]byte, error)
}

// ResolverSpec describes a resolver to AddResolver and UpdateResolver. Unlike ResolverInfo,
// which is what the Service holds for a registered resolver, its addresses are keyed by the
// port names as configured and it has no PKI ID, which the Service derives from ID. The
// Service copies Aliases and ID, so the caller may reuse them.
type ResolverSpec struct {
	// Name is the node's name. AddResolver merges a spec into the resolver that Name already
	// identifies (see [Service.AddResolver]). An empty name matches no resolver, so unnamed
	// resolvers are never merged.
	Name string
	// Domain is the node's domain; with Name, it indexes the resolver as name.domain.
	Domain string
	// Organization is the organization the node belongs to, empty if none is configured.
	Organization string
	// Addresses maps port names (Listen, View, P2P, matched case-insensitively) to
	// addresses. Nil means the node has no address; an unknown or repeated port name is an
	// error.
	Addresses map[string]string
	// Aliases are further names the resolver is found by; nil means none.
	Aliases []string
	// ID is the node's identity. Nil leaves the resolver unindexed by identity.
	ID []byte
}

// ResolverInfo carries information about a resolver including its identity,
// network addresses, and aliases.
type ResolverInfo struct {
	// ID is the FSC node identity of the resolver.
	ID []byte
	// Name is the node's name, empty if it has none.
	Name string
	// Domain is the node's domain; with Name, it identifies the resolver as name.domain.
	Domain string
	// Organization is the organization the node belongs to, empty if none is
	// configured.
	Organization string
	// Addresses maps port names to the node's addresses; empty when the node has no address.
	Addresses map[PortName]string
	// Aliases are further names the resolver is found by; nil means none.
	Aliases []string
	// PKI is the public-key ID the Service derives from ID; nil if no PublicKeyExtractor
	// extracts a public key from ID.
	PKI []byte
}

// Resolver is a party the Service knows: its identity, network addresses and aliases, and the
// public-key ID the Service derives from the identity on first use.
//
// Once a Resolver is registered with a Service, the Service never modifies it except to set
// the public-key ID. UpdateResolver registers an updated copy instead, so a Resolver returned
// by [Service.GetResolver] or [Service.Resolver] does not reflect later updates.
// [Service.Resolver] returns the public-key ID with the Resolver.
type Resolver struct {
	info    ResolverInfo
	pkiLock sync.RWMutex // guards info.PKI
	// identities are further identities of the party, from local configuration or the node's
	// own, that AddResolver and AddLocalIdentities register. They are indexed like ID, are
	// never stored, and are guarded by the Service's resolversMutex.
	identities []view.Identity
}

// NewResolver returns a Resolver for info, as the Service builds one when it registers info.
func NewResolver(info ResolverInfo) *Resolver { return &Resolver{info: info} }

// GetName returns the name of the resolver.
func (r *Resolver) GetName() string { return r.info.Name }

// GetID returns the identity associated with this resolver.
func (r *Resolver) GetID() view.Identity { return r.info.ID }

// GetOrganization returns the organization the node belongs to, empty if none is configured.
func (r *Resolver) GetOrganization() string { return r.info.Organization }

// GetAddress returns the address for the specified port name.
func (r *Resolver) GetAddress(port PortName) string { return r.info.Addresses[port] }

// GetAddresses returns all addresses mapped by port name.
func (r *Resolver) GetAddresses() map[PortName]string { return r.info.Addresses }

// Service manages endpoint resolution, identity binding, and PKI extraction
// for the view service layer.
type Service struct {
	resolvers []*Resolver
	// resolversMap indexes resolvers by name, name.domain, aliases, addresses, ID and
	// PKI ID. It never holds the empty key, so an empty label, identity or name matches
	// no resolver.
	resolversMap   map[string]*Resolver
	resolversMutex sync.RWMutex
	bindingKVS     vstore.BindingStore

	rejectionsCounter atomic.Pointer[security.Rejections]

	pkiExtractorsLock      sync.RWMutex
	publicKeyExtractors    []PublicKeyExtractor
	publicKeyIDSynthesizer PublicKeyIDSynthesizer
}

// NewService returns a new instance of the view-sdk endpoint service
func NewService(bindingKVS vstore.BindingStore) (*Service, error) {
	er := &Service{
		bindingKVS:             bindingKVS,
		publicKeyExtractors:    []PublicKeyExtractor{},
		publicKeyIDSynthesizer: DefaultPublicKeyIDSynthesizer{},
		resolvers:              []*Resolver{},
		resolversMap:           map[string]*Resolver{},
	}
	return er, nil
}

// GetService returns the endpoint service registered in sp, or an error if there is none.
func GetService(sp view.ServiceProvider) (*Service, error) {
	return lookup.Get[*Service](sp)
}

// Resolve returns the identity, a copy of the addresses and the PKI ID of the resolver of id.
// It finds the resolver as GetResolver does and returns the same errors: a binding of id is
// followed only when no resolver matches id itself.
func (r *Service) Resolve(ctx context.Context, id view.Identity) (view.Identity, map[PortName]string, []byte, error) {
	resolver, raw, err := r.Resolver(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if resolver == nil {
		return nil, nil, raw, nil
	}
	logger.DebugfContext(ctx, "resolved [%s] to [%s] with ports [%v]", id, resolver.GetID(), resolver.GetAddresses())
	out := map[PortName]string{}
	maps.Copy(out, resolver.GetAddresses())
	return resolver.GetID(), out, raw, nil
}

// GetResolver returns the resolver of id: the resolver the index holds under id, or else the
// resolver of the long-term identity the binding store holds for id. The index holds a resolver
// under its identities and also under its name, name.domain, aliases, addresses and PKI ID, so a
// match, even one whose GetID is a given node's identity, does not show that id is an identity
// of that node; use [Service.IsBoundTo] for that. If no resolver matches, the error wraps
// [ErrNotFound]; an error of the binding store is returned as is.
func (r *Service) GetResolver(ctx context.Context, id view.Identity) (*Resolver, error) {
	return r.lookupResolver(ctx, id)
}

// Bind associates ephemeral identities with a long-term identity in the binding store.
// Identities that are equal to the longTerm identity are filtered out.
//
// Binding an identity a remote party sent is a trust decision: the binding decides which party
// that identity resolves to, so the caller must hold proof that longTerm owns each ephemeral, or
// bind only identities from local configuration. Register identities from local configuration
// and the node's own with AddLocalIdentities instead when a resolver has longTerm: those are not
// stored, so they follow the configuration on every start.
//
// Bind does not let a bind take over an existing binding: an ephemeral already bound to another
// long-term identity keeps that binding, and the conflict is counted as
// security.KindBindingConflict. An ephemeral that the resolver index holds for a resolver, as an
// alias or an identity AddResolver or AddLocalIdentities registered, is not stored either: it
// counts as a conflict if the resolver is not longTerm's, and is dropped without a count if it is.
// Bind never binds a known long-term identity, the identity of a registered resolver or an
// identity the store holds as a long-term identity, as an ephemeral, since that would redirect it
// to longTerm; such an ephemeral is not bound, and the refusal is counted as
// security.KindBindingRefused. All counts are per ephemeral, so a call with two refused ephemerals
// counts two refusals. Conflicts and refusals are not errors: Bind returns an error only if the
// store fails. Use BindProven to replace an existing binding once ownership is proven. A longTerm
// that is an identity of a resolver, such as an alias or its Fabric MSP identity, is bound as the
// resolver's identity, so a binding stored for longTerm itself is not followed.
func (r *Service) Bind(ctx context.Context, longTerm view.Identity, ephemeralIDs ...view.Identity) error {
	longTerm = r.canonical(longTerm)
	toBind, refused, conflicting := r.splitBindable(longTerm, ephemeralIDs)
	for range refused {
		r.reportRefused(ctx, longTerm)
	}
	for range conflicting {
		r.reportConflict(ctx, longTerm)
	}
	if len(toBind) == 0 {
		return nil
	}
	storeErr := r.bindingKVS.PutBindings(ctx, longTerm, toBind...)
	if storeErr != nil && !errors.Is(storeErr, vstore.ErrBindingRefused) {
		return errors.WithMessage(storeErr, "failed storing bindings")
	}

	for _, id := range toBind {
		lt, err := r.bindingKVS.GetLongTerm(ctx, id)
		if err != nil {
			return errors.WithMessagef(err, "failed reading binding of [%s]", id)
		}
		// An ephemeral the store refused keeps its self-row; count each one, like resolver
		// refusals. An ephemeral that is the long term longTerm is bound to is dropped, not refused.
		if lt.Equal(id) {
			if storeErr != nil && !r.sameLongTerm(ctx, id, longTerm) {
				r.reportRefused(ctx, longTerm)
			}
			continue
		}
		if !lt.IsNone() && !lt.Equal(longTerm) && !r.sameLongTerm(ctx, lt, longTerm) {
			r.reportConflict(ctx, longTerm)
		}
	}
	return nil
}

// BindProven binds ephemeral to exactly longTerm, replacing any existing binding of ephemeral,
// and does not resolve longTerm through a binding of its own. It must only be called after
// verifying that longTerm proved ownership of ephemeral, since it lets the caller take over an
// identity bound to another party. Like Bind, it refuses a known long-term identity as
// ephemeral, counting security.KindBindingRefused, and in that case returns an error wrapping
// driver.ErrBindingRefused. It returns such an error too, counting security.KindBindingConflict,
// for an ephemeral the resolver index holds for a resolver other than longTerm's. An ephemeral
// equal to longTerm, or one the index holds for longTerm's own resolver, is not bound.
func (r *Service) BindProven(ctx context.Context, longTerm, ephemeral view.Identity) error {
	toBind, refused, conflicting := r.splitBindable(longTerm, []view.Identity{ephemeral})
	if len(refused) != 0 {
		r.reportRefused(ctx, longTerm)
		return errors.Wrapf(vstore.ErrBindingRefused, "[%s] is the identity of a resolver", ephemeral)
	}
	if len(conflicting) != 0 {
		r.reportConflict(ctx, longTerm)
		return errors.Wrapf(vstore.ErrBindingRefused, "[%s] belongs to another resolver by configuration", ephemeral)
	}
	if len(toBind) == 0 {
		return nil
	}
	previous, err := r.bindingKVS.GetLongTerm(ctx, ephemeral)
	if err != nil {
		return errors.WithMessagef(err, "failed reading binding of [%s]", ephemeral)
	}
	// not atomic with the checks above; safe because the caller proved ownership of ephemeral
	if err := r.bindingKVS.ReplaceBinding(ctx, longTerm, ephemeral); err != nil {
		if errors.Is(err, vstore.ErrBindingRefused) {
			r.reportRefused(ctx, longTerm)
		}
		return errors.WithMessage(err, "failed storing binding")
	}
	current, err := r.bindingKVS.GetLongTerm(ctx, ephemeral)
	if err != nil {
		return errors.WithMessagef(err, "failed reading binding of [%s]", ephemeral)
	}
	if !previous.IsNone() && !previous.Equal(current) {
		logger.WarnfContext(ctx, "proven binding of [%s] to [%s] replaced its binding to [%s]", ephemeral, current, previous)
	}
	return nil
}

// SetRejections makes Bind, BindProven, AddResolver and AddLocalIdentities report the
// bindings they refuse and the conflicting ones to rj. Until it is called, the reports
// are discarded. It is safe to call concurrently with those methods.
func (r *Service) SetRejections(rj *security.Rejections) {
	r.rejectionsCounter.Store(rj)
}

func (r *Service) rejections() *security.Rejections {
	if rj := r.rejectionsCounter.Load(); rj != nil {
		return rj
	}
	return security.GetRejections(noServices{})
}

// noServices is a view.ServiceProvider without services.
type noServices struct{}

func (noServices) GetService(any) (any, error) { return nil, ErrNotFound }

// splitBindable sorts ephemeralIDs for a bind to longTerm. An identity equal to longTerm is
// dropped. The identity of a resolver is refused, and an identity the resolver index holds for
// a resolver other than longTerm's, such as its alias or Fabric MSP identity, conflicts, since a
// stored row would never be used for it. An identity the index holds for longTerm's own resolver
// is dropped. The rest are returned in toBind.
func (r *Service) splitBindable(longTerm view.Identity, ephemeralIDs []view.Identity) (toBind, refused, conflicting []view.Identity) {
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()
	owner, _ := r.localResolver(longTerm)
	for _, id := range ephemeralIDs {
		if longTerm.Equal(id) {
			continue
		}
		// resolversMap also indexes names, aliases and addresses, so match the resolver's ID
		if res, ok := r.resolversMap[string(id)]; ok && len(id) != 0 && id.Equal(res.info.ID) {
			refused = append(refused, id)
			continue
		}
		if res, ok := r.localResolver(id); ok {
			if res != owner {
				conflicting = append(conflicting, id)
			}
			continue
		}
		toBind = append(toBind, id)
	}
	return toBind, refused, conflicting
}

// reportConflict counts a bind of an ephemeral that another long-term identity, or another
// resolver, already has; Rejections.Report writes the rate-limited warn line.
func (r *Service) reportConflict(ctx context.Context, longTerm view.Identity) {
	r.rejections().Report(ctx, security.Rejection{Kind: security.KindBindingConflict, Peer: longTerm, Reason: "ephemeral already bound to another long-term identity"})
}

// reportRefused counts a refused bind; Rejections.Report writes the rate-limited warn line.
func (r *Service) reportRefused(ctx context.Context, longTerm view.Identity) {
	r.rejections().Report(ctx, security.Rejection{Kind: security.KindBindingRefused, Peer: longTerm, Reason: "long-term identity bound as ephemeral"})
}

// sameLongTerm reports whether a and b are bound to the same long-term identity.
func (r *Service) sameLongTerm(ctx context.Context, a, b view.Identity) bool {
	lt, err := r.bindingKVS.GetLongTerm(ctx, b)
	return err == nil && lt.Equal(a)
}

// IsBoundTo checks if two identities belong to the same long-term identity. An identity of a
// resolver, its ID, an alias or an identity AddResolver or AddLocalIdentities registered,
// belongs to the resolver's ID; any other identity to the long-term identity the binding store
// holds for it.
func (r *Service) IsBoundTo(ctx context.Context, a, b view.Identity) bool {
	la, lb := r.longTermOf(ctx, a), r.longTermOf(ctx, b)
	return !la.IsNone() && la.Equal(lb)
}

// longTermOf returns the ID of the resolver id is an identity of, as localResolver defines it.
// For any other id it returns the long-term identity the binding store holds, mapped to its
// resolver's ID in the same way, or nil.
func (r *Service) longTermOf(ctx context.Context, id view.Identity) view.Identity {
	r.resolversMutex.RLock()
	resolver, ok := r.localResolver(id)
	r.resolversMutex.RUnlock()
	if ok {
		return resolver.info.ID
	}
	lt, err := r.bindingKVS.GetLongTerm(ctx, id)
	if err != nil {
		logger.Errorf("error fetching entry [%s]: %v", id, err)
		return nil
	}
	if lt.IsNone() {
		return nil
	}
	return r.canonical(lt)
}

// canonical returns the ID of the resolver id is an identity of, as localResolver defines it,
// and id otherwise.
func (r *Service) canonical(id view.Identity) view.Identity {
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()
	if resolver, ok := r.localResolver(id); ok {
		return resolver.info.ID
	}
	return id
}

// localResolver returns the resolver id is an identity of: its ID, one of its aliases, or one
// of the identities AddResolver and AddLocalIdentities registered. Names and addresses, which
// the resolver index also holds, are not identities. The caller must hold resolversMutex.
func (r *Service) localResolver(id view.Identity) (*Resolver, bool) {
	resolver, ok := r.resolversMap[string(id)]
	if ok && (id.Equal(resolver.info.ID) || slices.Contains(resolver.info.Aliases, string(id)) || slices.ContainsFunc(resolver.identities, id.Equal)) {
		return resolver, true
	}
	return nil, false
}

// GetIdentity returns the identity associated with the given public key ID or label.
// A non-empty pkID is authoritative: the label is looked up only when pkID is empty, since
// a label is matched against names, aliases and addresses, none of which a remote peer
// proves. An empty label is not looked up. To accept a resolver name only, use
// [Service.IdentityByName].
func (r *Service) GetIdentity(label string, pkID []byte) (view.Identity, error) {
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()

	key := label
	if len(pkID) != 0 {
		key = string(pkID)
	}
	if resolver, ok := r.resolversMap[key]; ok && len(key) != 0 {
		return resolver.info.ID, nil
	}

	return nil, errors.Wrapf(ErrNotFound, "identity not found at [%s,%s]", label, view.Identity(pkID))
}

// IdentityByName returns the identity of the resolver called name. Unlike GetIdentity, it
// matches no name.domain, alias, address, identity or PKI ID, so it suits a name a user typed.
// If several resolvers have the name, it returns the one added last, as GetIdentity does. If
// no resolver has the name, or name is empty, the error wraps ErrNotFound.
func (r *Service) IdentityByName(name string) (view.Identity, error) {
	if len(name) == 0 {
		return nil, errors.Wrap(ErrNotFound, "empty resolver name")
	}
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()

	// scan rather than index, since another resolver's alias may have taken the name's key;
	// backwards, so the resolver added last wins
	for _, resolver := range slices.Backward(r.resolvers) {
		if resolver.info.Name == name {
			return resolver.info.ID, nil
		}
	}
	return nil, errors.Wrapf(ErrNotFound, "no resolver called [%s]", name)
}

// UpdateResolver looks up the resolver that spec.Name matches in the index (by name,
// name.domain, alias, address, ID or PKI ID), replaces its addresses with spec.Addresses,
// adds the aliases of spec it does not have yet, and returns its ID. Domain, Organization
// and ID of spec are ignored for an existing resolver.
//
// The resolver is replaced by an updated copy at the same position in Resolvers. The copy
// is indexed like a newly added resolver, taking over its keys from any other resolver
// that holds them; keys of the old resolver that the copy no longer has, such as replaced
// addresses, are removed unless another resolver holds them. Resolvers obtained before
// the update keep the old addresses.
//
// If spec.Name matches no resolver, UpdateResolver behaves like AddResolver. An empty name
// matches no resolver. UpdateResolver returns an error, and changes nothing, if an address
// key is not a port name accepted by AddResolver.
func (r *Service) UpdateResolver(ctx context.Context, spec ResolverSpec) (view.Identity, error) {
	logger.Debugf("updating resolver [%s,%s,%s,%v,%v,%s]", spec.Name, spec.Domain, spec.Organization, spec.Addresses, spec.Aliases, view.Identity(spec.ID))

	ports, err := ConvertAddresses(spec.Addresses)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed updating resolver [%s]", spec.Name)
	}

	r.resolversMutex.Lock()
	old, ok := r.resolversMap[spec.Name]
	if ok {
		old.pkiLock.RLock()
		updated := &Resolver{info: old.info}
		old.pkiLock.RUnlock()
		updated.info.Addresses = ports
		updated.info.Aliases = slices.Clone(old.info.Aliases)
		updated.identities = slices.Clone(old.identities)
		for _, alias := range spec.Aliases {
			if len(alias) != 0 && !slices.Contains(updated.info.Aliases, alias) {
				updated.info.Aliases = append(updated.info.Aliases, alias)
			}
		}

		r.unindexResolver(old)
		// every resolver in resolversMap is also in r.resolvers, since appendResolver,
		// RemoveResolver and UpdateResolver change both together under the write lock, so
		// the index is never -1
		r.resolvers[slices.Index(r.resolvers, old)] = updated
		r.indexResolver(updated, updated.info.PKI)
		r.resolversMutex.Unlock()
		return updated.info.ID, nil
	}
	r.resolversMutex.Unlock()

	return r.AddResolver(ctx, spec)
}

// AddResolver registers the resolver spec describes and returns nil. If spec.Name already
// matches a resolver in the index (by name, name.domain, alias, address, ID or PKI ID),
// AddResolver registers the ID and aliases of spec as identities of that resolver, as
// AddLocalIdentities does, and returns the resolver's identity instead; addresses are only
// validated, and Domain and Organization are ignored. Node configurations
// rely on this: replicas of a node share its name, and a Fabric resolver attaches a node's MSP
// identity to its FSC identity by reusing the node's name. Since they are not stored, these
// identities follow the configuration on every start. spec.ID and spec.Aliases must come from
// local configuration or be the node's own.
//
// An empty spec.Name matches no resolver, so each resolver without a name is registered
// separately and is reachable only by its aliases, addresses, ID and PKI ID. The config
// loaders reject entries without a name, so only programmatic callers register such
// resolvers.
//
// Each address key must name a PortName (Listen, View or P2P), compared case-insensitively,
// at most once; AddResolver returns an error, and registers nothing, for any other key.
func (r *Service) AddResolver(ctx context.Context, spec ResolverSpec) (view.Identity, error) {
	name, aliases, id := spec.Name, slices.Clone(spec.Aliases), slices.Clone(spec.ID)
	logger.Debugf("adding resolver [%s,%s,%s,%v,%v,%s]", name, spec.Domain, spec.Organization, spec.Addresses, aliases, view.Identity(id))

	ports, err := ConvertAddresses(spec.Addresses)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed adding resolver [%s]", name)
	}

	ids := []view.Identity{id}
	for _, alias := range aliases {
		ids = append(ids, view.Identity(alias))
	}
	// clashing aliases?
	r.resolversMutex.RLock()
	for _, alias := range aliases {
		if existing, ok := r.resolversMap[alias]; ok && existing.info.Name != name {
			logger.Warnf("alias [%s] already defined by resolver [%s]", alias, existing.info.Name)
		}
	}
	r.resolversMutex.RUnlock()

	newResolver := &Resolver{info: ResolverInfo{
		Name:         name,
		Domain:       spec.Domain,
		Organization: spec.Organization,
		Addresses:    ports,
		Aliases:      aliases,
		ID:           id,
	}}
	pkiID := r.pkiResolve(newResolver)

	r.resolversMutex.Lock()
	// a resolver with the same name, such as one a replica's entry or a Fabric entry reuses
	resolver, ok := r.resolversMap[name]
	if !ok {
		r.appendResolver(newResolver, pkiID)
		r.resolversMutex.Unlock()
		return nil, nil
	}
	refused, conflicts := r.attach(resolver, ids)
	r.resolversMutex.Unlock()
	r.reportAttach(ctx, resolver.info.ID, refused, conflicts)
	return resolver.info.ID, nil
}

// AddLocalIdentities registers ids, which the node knows to belong to longTerm because they
// come from its local configuration or are its own, as identities of the resolver whose identity
// is longTerm. They are kept in memory only, so they follow the configuration on every start, and
// a binding stored before, for example to an identity since rotated, does not shadow them:
// GetResolver resolves them to the resolver, and IsBoundTo holds between them and longTerm. An id
// that already belongs to a resolver is left to it: if it is the identity of another resolver
// the attempt is counted as security.KindBindingRefused, if it is another identity of another
// resolver as security.KindBindingConflict. If no resolver has longTerm, AddLocalIdentities
// returns an error wrapping ErrNotFound. Never pass it an identity a remote party sent, nor one
// that is created at runtime, such as an Idemix pseudonym: those are bound with Bind.
func (r *Service) AddLocalIdentities(ctx context.Context, longTerm view.Identity, ids ...view.Identity) error {
	r.resolversMutex.Lock()
	resolver, ok := r.resolversMap[string(longTerm)]
	if !ok || !longTerm.Equal(resolver.info.ID) {
		r.resolversMutex.Unlock()
		return errors.Wrapf(ErrNotFound, "no resolver has [%s]", longTerm)
	}
	refused, conflicts := r.attach(resolver, ids)
	r.resolversMutex.Unlock()
	r.reportAttach(ctx, longTerm, refused, conflicts)
	return nil
}

// attach registers each of ids that no resolver has yet as an identity of resolver, and counts
// those that are the identity of another resolver and those that another resolver has otherwise.
// The caller must hold resolversMutex for writing.
func (r *Service) attach(resolver *Resolver, ids []view.Identity) (refused, conflicts int) {
	for _, id := range ids {
		if len(id) == 0 {
			continue
		}
		other, ok := r.resolversMap[string(id)]
		switch {
		case !ok:
			resolver.identities = append(resolver.identities, id)
			r.resolversMap[string(id)] = resolver
		case other == resolver:
		case id.Equal(other.info.ID):
			refused++
		default:
			conflicts++
		}
	}
	return refused, conflicts
}

// reportAttach counts the refusals and conflicts attach found for longTerm.
func (r *Service) reportAttach(ctx context.Context, longTerm view.Identity, refused, conflicts int) {
	for range refused {
		r.reportRefused(ctx, longTerm)
	}
	for range conflicts {
		r.reportConflict(ctx, longTerm)
	}
}

// RemoveResolver removes the resolver that id matches in the index (by name, name.domain,
// alias, address, ID, PKI ID or an identity AddResolver or AddLocalIdentities registered for
// it), together with all those keys, and returns true. If id matches no resolver, it returns
// false and an error wrapping ErrNotFound.
//
// Removal changes lookups and, through Resolvers, the websocket trust anchors only. It closes
// no connection or session to the node and deletes no binding: an identity the binding store binds to the removed resolver's ID no longer
// resolves.
func (r *Service) RemoveResolver(id view.Identity) (bool, error) {
	r.resolversMutex.Lock()
	defer r.resolversMutex.Unlock()

	resolver, ok := r.resolversMap[string(id)]
	if !ok {
		return false, errors.Wrapf(ErrNotFound, "cannot find resolver for [%s]", id)
	}
	r.unindexResolver(resolver)
	r.resolvers = slices.DeleteFunc(r.resolvers, func(value *Resolver) bool { return value == resolver })
	return true, nil
}

// AddPublicKeyExtractor adds a public key extractor to the service.
// Returns an error if the extractor is nil.
func (r *Service) AddPublicKeyExtractor(publicKeyExtractor PublicKeyExtractor) error {
	r.pkiExtractorsLock.Lock()
	defer r.pkiExtractorsLock.Unlock()

	if publicKeyExtractor == nil {
		return errors.New("pki resolver should not be nil")
	}
	r.publicKeyExtractors = append(r.publicKeyExtractors, publicKeyExtractor)
	return nil
}

// SetPublicKeyIDSynthesizer sets the synthesizer used to generate public key IDs.
func (r *Service) SetPublicKeyIDSynthesizer(publicKeyIDSynthesizer PublicKeyIDSynthesizer) {
	r.publicKeyIDSynthesizer = publicKeyIDSynthesizer
}

// ExtractPKI extracts and synthesizes a public key ID from the given identity.
// It tries each registered extractor in order until one succeeds.
// Returns nil if no extractor can extract a public key.
func (r *Service) ExtractPKI(id []byte) []byte {
	r.pkiExtractorsLock.RLock()
	defer r.pkiExtractorsLock.RUnlock()

	for _, extractor := range r.publicKeyExtractors {
		pk, err := extractor.ExtractPublicKey(id)
		if pk == nil {
			logger.Debugf("pki not resolved by [%s] for [%s]: [%s]", logging.Identifier(extractor), id, err)
			continue
		}
		logger.Debugf("pki resolved for [%s]", id)
		pkiID, err := r.publicKeyIDSynthesizer.PublicKeyID(pk)
		if err != nil {
			logger.Errorf("failed to synthesize public key ID for [%s]: %v", id, err)
			continue
		}
		return pkiID
	}
	logger.Warnf("cannot resolve pki for [%s]", id)
	return nil
}

// ResolveIdentities resolves a list of endpoint strings to their corresponding identities.
// Returns an error if any endpoint cannot be resolved.
func (r *Service) ResolveIdentities(endpoints ...string) ([]view.Identity, error) {
	var ids []view.Identity
	for _, endpoint := range endpoints {
		id, err := r.GetIdentity(endpoint, nil)
		if err != nil {
			return nil, errors.Wrapf(err, "cannot find the identity at %s", endpoint)
		}
		ids = append(ids, id)
	}

	return ids, nil
}

// Resolver returns the resolver GetResolver returns for id, and its PKI ID.
func (r *Service) Resolver(ctx context.Context, id view.Identity) (*Resolver, []byte, error) {
	resolver, err := r.lookupResolver(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return resolver, r.pkiResolve(resolver), nil
}

// Resolvers returns a snapshot of the registered resolvers. The maps and slices of each
// ResolverInfo belong to the Service: the caller may read them at any time but must not
// modify them.
func (r *Service) Resolvers() []ResolverInfo {
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()

	// PKI is written under pkiLock, not resolversMutex. Copy each resolver while
	// holding that lock so the copy does not race with pkiResolve. The lock order
	// is resolversMutex then pkiLock.
	var res []ResolverInfo
	for _, resolver := range r.resolvers {
		resolver.pkiLock.RLock()
		res = append(res, resolver.info)
		resolver.pkiLock.RUnlock()
	}
	return res
}

// appendResolver adds a resolver to the internal list and indexes it.
// The caller must hold resolversMutex for writing.
func (r *Service) appendResolver(newResolver *Resolver, pkiID []byte) {
	r.resolvers = append(r.resolvers, newResolver)
	r.indexResolver(newResolver, pkiID)
}

// indexResolver indexes a resolver in resolversMap by name, name.domain, aliases,
// addresses, ID and PKI ID, overwriting the entries of any other resolver under the same
// keys. Empty keys are skipped, and a resolver without a name is indexed by neither name
// nor name.domain. The caller must hold resolversMutex for writing.
func (r *Service) indexResolver(newResolver *Resolver, pkiID []byte) {
	if len(newResolver.info.Name) != 0 {
		// by name
		r.resolversMap[newResolver.info.Name] = newResolver
		// by name + domain
		r.resolversMap[newResolver.info.Name+"."+newResolver.info.Domain] = newResolver
	}
	// by alias
	for _, alias := range newResolver.info.Aliases {
		if len(alias) != 0 {
			r.resolversMap[alias] = newResolver
		}
	}

	// by addresses
	for _, address := range newResolver.info.Addresses {
		if len(address) != 0 {
			r.resolversMap[address] = newResolver
		}
	}

	// by id
	if len(newResolver.info.ID) != 0 {
		r.resolversMap[string(newResolver.info.ID)] = newResolver
	}
	for _, id := range newResolver.identities {
		// an identity another resolver has taken since stays with it
		if other, ok := r.resolversMap[string(id)]; !ok || other == newResolver {
			r.resolversMap[string(id)] = newResolver
		}
	}

	// by pkiResolver
	if len(pkiID) != 0 {
		r.resolversMap[string(pkiID)] = newResolver
	}
}

// unindexResolver deletes every resolversMap entry that points to resolver.
// The caller must hold resolversMutex for writing.
func (r *Service) unindexResolver(resolver *Resolver) {
	maps.DeleteFunc(r.resolversMap, func(_ string, value *Resolver) bool { return value == resolver })
}

// pkiResolve extracts and caches the PKI ID for a resolver.
// It uses double-checked locking to ensure thread-safe lazy initialization.
func (r *Service) pkiResolve(resolver *Resolver) []byte {
	resolver.pkiLock.RLock()
	if len(resolver.info.PKI) != 0 {
		resolver.pkiLock.RUnlock()
		return resolver.info.PKI
	}
	resolver.pkiLock.RUnlock()

	resolver.pkiLock.Lock()
	defer resolver.pkiLock.Unlock()
	if len(resolver.info.PKI) == 0 {
		resolver.info.PKI = r.ExtractPKI(resolver.info.ID)
	}
	return resolver.info.PKI
}

// resolver attempts to find a resolver for the given identity, checking both
// direct lookups and binding store lookups for long-term identities.
func (r *Service) lookupResolver(ctx context.Context, party view.Identity) (*Resolver, error) {
	// We can skip this check, but in case the long term was passed directly, this is going to spare us a DB lookup
	resolver, err := r.resolverByIdentity(party)
	if err == nil {
		return resolver, nil
	}
	logger.Debugf("resolving via binding for %s", party)
	longTerm, ltErr := r.bindingKVS.GetLongTerm(ctx, party)
	if ltErr != nil {
		return nil, ltErr
	}
	if longTerm.IsNone() || longTerm.Equal(party) {
		return nil, err
	}
	logger.Debugf("continue to [%s]", longTerm)
	resolver, err = r.resolverByIdentity(longTerm)
	if err != nil {
		return nil, errors.Wrapf(err, "[%s] is bound to [%s], which no resolver has", party, longTerm)
	}

	return resolver, nil
}

// resolverByIdentity looks up a resolver directly by identity without checking bindings.
func (r *Service) resolverByIdentity(party view.Identity) (*Resolver, error) {
	r.resolversMutex.RLock()
	defer r.resolversMutex.RUnlock()

	// by identity
	resolver, ok := r.resolversMap[string(party)]
	if ok {
		return resolver, nil
	}

	return nil, errors.Wrapf(ErrNotFound, "endpoint not found for identity %s", party.UniqueID())
}

// portNameMap maps lowercase port name strings to their PortName constants.
var portNameMap = map[string]PortName{
	strings.ToLower(string(ListenPort)): ListenPort,
	strings.ToLower(string(ViewPort)):   ViewPort,
	strings.ToLower(string(P2PPort)):    P2PPort,
}

// ConvertAddresses maps each key of o to its PortName, compared case-insensitively. It returns
// an error for a key that names no PortName or the same PortName as another key, so that a
// misspelled or repeated key fails instead of dropping an address.
func ConvertAddresses(o map[string]string) (map[PortName]string, error) {
	r := map[PortName]string{}
	for k, v := range o {
		port, ok := portNameMap[strings.ToLower(k)]
		if !ok {
			return nil, errors.Errorf("unknown address key [%s], expected one of [%s, %s, %s]", k, ListenPort, ViewPort, P2PPort)
		}
		if _, dup := r[port]; dup {
			return nil, errors.Errorf("duplicate address key [%s]", k)
		}
		r[port] = v
	}
	return r, nil
}
