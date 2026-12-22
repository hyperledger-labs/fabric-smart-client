/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/view/mock/sig_service.go -fake-name SigService . SigService

// SigService models a repository of sign and verify keys.
//
// Implemented by FSC only; methods may be added in minor releases.
type SigService interface {
	// GetSigner returns the signer bound to the passed identity.
	GetSigner(identity view.Identity) (view.Signer, error)

	// GetVerifier returns the verifier bound to the passed identity.
	GetVerifier(identity view.Identity) (view.Verifier, error)

	// GetSigningIdentity returns the signer identity bound to the passed identity.
	GetSigningIdentity(identity view.Identity) (view.SigningIdentity, error)

	// IsMe returns true if the passed identity is an identity the node has a signer for.
	IsMe(ctx context.Context, identity view.Identity) bool

	// AreMe returns the [view.Identity.UniqueID] of each passed identity the node has a signer
	// for, in no particular order.
	AreMe(ctx context.Context, identities ...view.Identity) []string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/view/mock/sig_deserializer.go -fake-name SigDeserializer . SigDeserializer

// SigDeserializer turns serialized identities into signers and verifiers.
type SigDeserializer interface {
	// DeserializeVerifier returns the verifier for the passed serialized identity.
	DeserializeVerifier(raw []byte) (view.Verifier, error)

	// DeserializeSigner returns the signer for the passed serialized identity.
	DeserializeSigner(raw []byte) (view.Signer, error)

	// Info returns a human-readable description of the passed serialized identity.
	// auditInfo is optional, and an implementation may ignore it.
	Info(raw, auditInfo []byte) (string, error)
}
