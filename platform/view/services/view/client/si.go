/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package client

import (
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/services/signature"
)

// NewX509SigningIdentity returns a new signing identity for the given certificate and secret key paths.
func NewX509SigningIdentity(certPath, skPath string) (SigningIdentity, error) {
	cert, err := os.ReadFile(certPath)
	if err != nil {
		return nil, errors.Wrapf(err, "failed reading certificate from [%s]", certPath)
	}
	sk, err := os.ReadFile(skPath)
	if err != nil {
		return nil, errors.Wrapf(err, "failed reading secret key from [%s]", skPath)
	}
	signer, err := signature.NewSigner(sk)
	if err != nil {
		return nil, errors.Wrapf(err, "failed loading signer from [%s]", skPath)
	}

	return newSigningIdentity(cert, signer), nil
}

// Signer models a message signer.
type Signer interface {
	// Sign signs the given message.
	Sign(msg []byte) (signature []byte, err error)
}

type signingIdentity struct {
	serialized []byte
	signer     Signer
}

func newSigningIdentity(serialized []byte, signer Signer) *signingIdentity {
	return &signingIdentity{
		serialized: serialized,
		signer:     signer,
	}
}

// Serialize returns the serialized identity.
func (s *signingIdentity) Serialize() ([]byte, error) {
	return s.serialized, nil
}

// Sign signs the given message.
func (s *signingIdentity) Sign(message []byte) ([]byte, error) {
	return s.signer.Sign(message)
}
