/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/view/id/canonical"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// ResponderAuthorizer decides whether a remote node may start a responder.
type ResponderAuthorizer interface {
	// Authorize returns nil if caller may start the responder. caller is the FSC node identity
	// the transport authenticated, resolved from the first message's sender. A refusal returns
	// an error wrapping ErrDenied; any other error is an authorizer failure. Authorize must
	// return once ctx is done, and may be called concurrently.
	Authorize(ctx context.Context, caller Identity) error
}

// AuthorizerFunc adapts a function to ResponderAuthorizer.
type AuthorizerFunc func(ctx context.Context, caller Identity) error

// Authorize calls f(ctx, caller).
func (f AuthorizerFunc) Authorize(ctx context.Context, caller Identity) error {
	return f(ctx, caller)
}

// AllowIdentities returns an authorizer that admits a caller whose identity is one of ids, and
// refuses any other caller, an empty one included, with an error wrapping ErrDenied. Identities
// are compared in the form id.CanonicalIdentity of platform/view/services/id gives, so two PEM
// encodings of the same certificate match. An empty identity in ids admits nobody.
func AllowIdentities(ids ...Identity) ResponderAuthorizer {
	allowed := make(map[string]bool, len(ids))
	for _, i := range ids {
		// Skipping empty identities keeps the empty key out of allowed, so an empty caller,
		// whose canonical form is empty, matches nothing.
		if !i.IsNone() {
			allowed[string(canonical.Identity(i))] = true
		}
	}
	return AuthorizerFunc(func(_ context.Context, caller Identity) error {
		if !allowed[string(canonical.Identity(caller))] {
			return errors.Wrapf(ErrDenied, "node [%s] may not start this view", caller)
		}
		return nil
	})
}

// ProtocolView is implemented by an initiator view that runs a protocol with a stable name.
// The sessions it opens with Context.GetSession carry the name "<component>/<name>", and the
// responder registered for it with the view service's WithProtocol answers them, even after
// the view's Go type moved to another package. A view it runs in a child context opens
// sessions under the name when it passes Initiator() as the caller to GetSession, as FSC's
// bundled views do.
type ProtocolView interface {
	View
	// Protocol returns the component and name of the protocol the view runs. Both must match
	// [a-z0-9-]+; otherwise the view's sessions carry no protocol name.
	Protocol() (component, name string)
}
