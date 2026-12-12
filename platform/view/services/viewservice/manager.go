/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/lookup"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Manager starts views on a node. The view SDK registers one in the node's service registry.
//
// Implemented by FSC only; methods may be added in minor releases.
type Manager interface {
	// NewView returns a new view instance from the factory registered for id, built from in.
	NewView(id string, in []byte) (view.View, error)
	// InitiateView runs v as the initiator of a new protocol, in a fresh context under ctx, and
	// returns its result.
	InitiateView(ctx context.Context, v view.View) (any, error)
}

// GetManager returns the view manager registered in sp, or an error if there is none.
func GetManager(sp view.ServiceProvider) (Manager, error) {
	return lookup.Get[Manager](sp)
}

// IdentityProvider gives the identities of a node: the default one and those with a label.
//
// Implemented by FSC only; methods may be added in minor releases.
type IdentityProvider interface {
	// Identity returns the identity for the given label.
	Identity(string) view.Identity
	// DefaultIdentity returns the default identity.
	DefaultIdentity() view.Identity
}
