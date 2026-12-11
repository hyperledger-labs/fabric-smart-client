/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

// VerifyingIdentity is an identity that can verify signatures produced by its signing counterpart.
type VerifyingIdentity interface {
	// Serialize returns the byte representation of this identity.
	Serialize() ([]byte, error)

	// Verify verifies the signature over the passed message.
	Verify(message, signature []byte) error
}

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o mock/signing_identity.go -fake-name SigningIdentity . SigningIdentity

// SigningIdentity is an identity that holds the private material to sign messages.
type SigningIdentity interface {
	VerifyingIdentity

	// Sign signs message bytes and returns the signature or an error on failure.
	Sign(message []byte) ([]byte, error)

	// GetPublicVersion returns the verifying counterpart of this identity.
	GetPublicVersion() VerifyingIdentity
}

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o mock/signer.go -fake-name Signer . Signer

// Signer is an interface which wraps the Sign method.
type Signer interface {
	// Sign signs message bytes and returns the signature or an error on failure.
	Sign(message []byte) ([]byte, error)
}

// SerializableSigner is a signer that can serialize the identity it signs for.
type SerializableSigner interface {
	// Serialize returns the byte representation of the signer's identity.
	Serialize() ([]byte, error)

	// Sign signs message bytes and returns the signature or an error on failure.
	Sign(message []byte) ([]byte, error)
}

//go:generate counterfeiter -header ../../scripts/mock-header.txt -o mock/verifier.go -fake-name Verifier . Verifier

// Verifier is an interface which wraps the Verify method.
type Verifier interface {
	// Verify verifies the signature over the passed message.
	Verify(message, sigma []byte) error
}
