/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/signer_info_store.go -fake-name SignerInfoStore . SignerInfoStore

// SignerInfoStore stores the identities known as signers.
type SignerInfoStore interface {
	// FilterExistingSigners returns the identities among ids that are stored as
	// signers.
	FilterExistingSigners(ctx context.Context, ids ...view.Identity) ([]view.Identity, error)
	// PutSigner stores id as a signer. Storing a signer already stored returns
	// nil.
	PutSigner(ctx context.Context, id view.Identity) error
}

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/audit_info_store.go -fake-name AuditInfoStore . AuditInfoStore

// AuditInfoStore stores the audit info of identities. It is write-once:
// PutAuditInfo with the audit info already stored returns nil, and with
// different audit info returns an error wrapping [ErrConflict] and keeps the
// stored value.
type AuditInfoStore interface {
	// GetAuditInfo returns the audit info of id, or nil when there is none.
	GetAuditInfo(ctx context.Context, id view.Identity) ([]byte, error)
	// PutAuditInfo stores info as the audit info of id.
	PutAuditInfo(ctx context.Context, id view.Identity, info []byte) error
}

//go:generate counterfeiter -header ../../../../../scripts/mock-header.txt -o ../../../../../internal/view/mock/binding_store.go -fake-name BindingStore . BindingStore

// BindingStore binds ephemeral identities to the long-term identity they
// belong to. A long-term identity is bound to itself.
type BindingStore interface {
	// GetLongTerm returns the long-term identity ephemeral is bound to, or nil
	// when it is not bound.
	GetLongTerm(ctx context.Context, ephemeral view.Identity) (view.Identity, error)
	// HaveSameBinding reports whether this and that are bound to the same
	// long-term identity. It returns an error unless both are bound.
	HaveSameBinding(ctx context.Context, this, that view.Identity) (bool, error)
	// PutBindings binds each ephemeral to longTerm, or to the long-term identity
	// longTerm is bound to, and binds that long-term identity to itself unless
	// it is already bound to another identity. It returns an error if ephemeral
	// holds more identities than the store accepts in one call; otherwise it
	// does nothing if ephemeral is empty or longTerm is nil. An ephemeral
	// already bound elsewhere keeps its binding without an error. An ephemeral
	// that is a long-term identity is not bound, and PutBindings returns an
	// error wrapping [ErrBindingRefused] after binding the others.
	PutBindings(ctx context.Context, longTerm view.Identity, ephemeral ...view.Identity) error
	// ReplaceBinding binds ephemeral to exactly longTerm, replacing any existing
	// binding of ephemeral, and binds longTerm to itself unless it is already
	// bound. It does nothing if longTerm or ephemeral is empty or if they are
	// equal. If ephemeral is a long-term identity, it writes nothing and returns
	// an error wrapping [ErrBindingRefused].
	ReplaceBinding(ctx context.Context, longTerm, ephemeral view.Identity) error
}
