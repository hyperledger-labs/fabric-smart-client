/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package viewservice is the API to the node's view service: the registry of view factories and
// responders, the manager that instantiates and runs views, and the helpers that run a view
// on a context.
package viewservice

import (
	"runtime/debug"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	iviewservice "github.com/hyperledger-labs/fabric-smart-client/internal/view/viewservice"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

// ResponderOption configures a responder registration. The options are the ones this
// package provides; callers combine them but cannot define their own.
type ResponderOption func(*responderEntry) error

// WithAuthorizer sets the authorizer that must accept the remote node before the responder
// starts.
func WithAuthorizer(a view.ResponderAuthorizer) ResponderOption {
	return func(e *responderEntry) error {
		e.authorizer = a
		return nil
	}
}

// WithIdentity sets the identity the responder runs as. Without it, the responder runs as the
// node's default identity.
func WithIdentity(id view.Identity) ResponderOption {
	return func(e *responderEntry) error {
		e.id = id
		return nil
	}
}

// WithProtocol also registers the responder under the protocol name "<component>/<name>", so
// that a peer finds it by that name whatever the Go type path of its initiator view. The
// initiator view states the name by implementing view.ProtocolView. component and name must match
// [a-z0-9-]+. A responder registered for one name answers sessions under it from initiators
// of any type; it is still found by the type path of initiatedBy, for peers whose initiator
// declares no name. A registration with a name that does not match fails.
func WithProtocol(component, name string) ResponderOption {
	return func(e *responderEntry) error {
		protocol := component + "/" + name
		if !iviewservice.IsProtocolName(protocol) {
			return errors.Errorf("invalid protocol name [%s]: want [a-z0-9-]+/[a-z0-9-]+", protocol)
		}
		e.protocol = protocol
		return nil
	}
}

// responderEntry is what an initiator ID resolves to: the responder and how it runs.
type responderEntry struct {
	view       view.View
	id         view.Identity
	authorizer view.ResponderAuthorizer
	// protocol is the name set with WithProtocol, empty if none.
	protocol string
}

// Registry is responsible for registering and retrieving view factories, views, and responders.
// It is safe for concurrent use.
type Registry struct {
	factoriesSync sync.RWMutex
	viewsSync     sync.RWMutex

	// responders maps an initiator view ID to the responder that answers it. One responder
	// can answer several initiators, each with its own identity and authorizer.
	responders map[string]*responderEntry
	// protocols maps a protocol name to its responder. It is a map of its own, so that a
	// protocol name never resolves to a type path that happens to look like one.
	protocols map[string]*responderEntry
	// views holds the views registered with an empty initiator, by view ID, for GetView.
	views     map[string]view.View
	factories map[string]view.Factory
}

// NewRegistry returns a new instance of the view registry.
func NewRegistry() *Registry {
	return &Registry{
		responders: map[string]*responderEntry{},
		protocols:  map[string]*responderEntry{},
		views:      map[string]view.View{},
		factories:  map[string]view.Factory{},
	}
}

// RegisterFactory registers a view factory for the given ID.
func (cm *Registry) RegisterFactory(id string, factory view.Factory) error {
	logger.Debugf("Register View Factory [%s,%t]", id, factory)
	cm.factoriesSync.Lock()
	defer cm.factoriesSync.Unlock()
	cm.factories[id] = factory
	return nil
}

// NewView returns a new view instance for the given ID and input.
func (cm *Registry) NewView(id string, in []byte) (f view.View, err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("new view triggered panic: %s\n%s\n", r, debug.Stack())
			err = errors.Wrapf(ErrViewInstantiationFailed, "panic creating view [%s]: %v", id, r)
		}
	}()

	cm.factoriesSync.RLock()
	factory, ok := cm.factories[id]
	cm.factoriesSync.RUnlock()
	if !ok {
		return nil, errors.Wrapf(ErrFactoryNotFound, "no factory found for id [%s]", id)
	}
	return factory.NewView(in)
}

// RegisterResponderFactory registers a responder view factory for the given initiator view.
func (cm *Registry) RegisterResponderFactory(factory view.Factory, initiatedBy any) error {
	responder, err := factory.NewView(nil)
	if err != nil {
		return err
	}
	return cm.RegisterResponder(responder, initiatedBy)
}

// RegisterResponder registers a responder view for the given initiator view.
func (cm *Registry) RegisterResponder(responder view.View, initiatedBy any) error {
	return cm.RegisterResponderWithOptions(responder, initiatedBy)
}

// RegisterResponderWithIdentity registers a responder view for the given initiator view and responder identity.
func (cm *Registry) RegisterResponderWithIdentity(responder view.View, id view.Identity, initiatedBy any) error {
	return cm.RegisterResponderWithOptions(responder, initiatedBy, WithIdentity(id))
}

// RegisterResponderWithOptions registers responder to answer initiatedBy, a view or a view ID.
// An empty view ID registers responder as a view that GetView returns instead; such a
// registration cannot have an authorizer, since no remote node starts it.
//
// A registration for an initiator that already has a responder replaces its responder and
// identity. It replaces the authorizer only if it sets one: a later registration without
// WithAuthorizer, such as a default one made by another module, keeps the existing authorizer
// instead of silently opening the responder to every peer. The same holds for a protocol name:
// a registration with WithProtocol for a name that already has a responder replaces it, and a
// later registration for the same initiator without WithProtocol keeps the name, and one with
// another name releases the old name. A name registered for one initiator cannot be registered
// for another: that registration fails.
func (cm *Registry) RegisterResponderWithOptions(responder view.View, initiatedBy any, opts ...ResponderOption) error {
	var initiatedByID string
	switch t := initiatedBy.(type) {
	case view.View:
		initiatedByID = cm.GetIdentifier(t)
	case string:
		initiatedByID = t
	default:
		return errors.New("initiatedBy must be a view or a string")
	}
	entry := &responderEntry{view: responder}
	for _, opt := range opts {
		if err := opt(entry); err != nil {
			return errors.WithMessage(err, "failed applying responder option")
		}
	}

	cm.viewsSync.Lock()
	defer cm.viewsSync.Unlock()

	logger.Debugf("registering responder [%s] for initiator [%s] with identity [%s] and protocol [%s]", view.GetIdentifier(responder), initiatedByID, entry.id, entry.protocol)
	if len(initiatedByID) == 0 {
		if entry.authorizer != nil || entry.protocol != "" {
			return errors.New("an authorizer or protocol needs an initiator")
		}
		cm.views[view.GetIdentifier(responder)] = responder
		return nil
	}
	old := cm.responders[initiatedByID]
	if old != nil {
		if entry.protocol == "" {
			entry.protocol = old.protocol
		}
		if entry.authorizer == nil {
			entry.authorizer = old.authorizer
		}
	}
	// A name belongs to one initiator, so that its responder and authorizer are those of that
	// initiator's registration and no other registration can take them over.
	if prev, ok := cm.protocols[entry.protocol]; ok && prev != old {
		return errors.Errorf("protocol [%s] is registered for another initiator", entry.protocol)
	}
	if old != nil && old.protocol != entry.protocol {
		delete(cm.protocols, old.protocol)
	}
	cm.responders[initiatedByID] = entry
	if entry.protocol != "" {
		cm.protocols[entry.protocol] = entry
	}
	return nil
}

// GetResponder returns the responder view for the given initiator view.
func (cm *Registry) GetResponder(initiatedBy any) (view.View, error) {
	var initiatedByID string
	switch t := initiatedBy.(type) {
	case view.View:
		initiatedByID = cm.GetIdentifier(t)
	case string:
		initiatedByID = t
	default:
		return nil, errors.New("initiatedBy must be a view or a string")
	}
	r, _, _, err := cm.ResponderForCaller("", initiatedByID)
	return r, err
}

// GetIdentifier returns the identifier for the given view.
func (*Registry) GetIdentifier(f view.View) string {
	return view.GetIdentifier(f)
}

// GetView returns the view registered with an empty initiator under the given ID.
func (cm *Registry) GetView(id string) (view.View, error) {
	cm.viewsSync.RLock()
	v, ok := cm.views[id]
	cm.viewsSync.RUnlock()
	if !ok {
		return nil, errors.Wrapf(ErrViewNotFound, "initiator not found for [%s]", id)
	}
	return v, nil
}

// ExistResponderForCaller returns the responder view and identity for the given caller identifier.
func (cm *Registry) ExistResponderForCaller(caller string) (view.View, view.Identity, error) {
	r, id, _, err := cm.ResponderForCaller("", caller)
	return r, id, err
}

// ResponderForCaller returns the responder registered for protocol, a protocol name, or, if
// protocol is empty or has no responder, for the initiator view ID caller. It also returns the
// identity the responder runs as (none for the default identity) and its authorizer (nil if any
// peer may start it). It returns an error wrapping view.ErrResponderNotFound if neither has one.
func (cm *Registry) ResponderForCaller(protocol, caller string) (view.View, view.Identity, view.ResponderAuthorizer, error) {
	cm.viewsSync.RLock()
	defer cm.viewsSync.RUnlock()

	e, ok := cm.protocols[protocol]
	if !ok {
		e, ok = cm.responders[caller]
	}
	if !ok {
		return nil, nil, nil, errors.Wrapf(view.ErrResponderNotFound, "no view found initiatable by [%s]", caller)
	}
	return e.view, e.id, e.authorizer, nil
}

// GetRegistry returns the view registry registered in sp, or an error if there is none.
func GetRegistry(sp view.ServiceProvider) (*Registry, error) {
	return lookup.Get[*Registry](sp)
}
