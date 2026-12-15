/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	vx509 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func NewIdentityFromBytes(raw []byte) (view.Identity, view.Verifier, error) {
	mspSI := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(raw, mspSI)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed unmarshalling to msp serialized identity")
	}

	genericPublicKey, err := vx509.PemDecodeKey(mspSI.IdBytes)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed parsing received public key")
	}
	verifier, err := sig.NewVerifier(genericPublicKey)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed creating verifier")
	}

	return raw, verifier, nil
}

// PemEncodeKey takes a Go key and converts it to bytes
func PemEncodeKey(key any) ([]byte, error) {
	var encoded []byte
	var err error
	var keyType string

	switch key.(type) {
	case *ecdsa.PrivateKey, *rsa.PrivateKey:
		keyType = "PRIVATE"
		encoded, err = x509.MarshalPKCS8PrivateKey(key)
	case *ecdsa.PublicKey, *rsa.PublicKey:
		keyType = "PUBLIC"
		encoded, err = x509.MarshalPKIXPublicKey(key)
	default:
		err = errors.Errorf("Programming error, unexpected key type %T", key)
	}
	if err != nil {
		return nil, err
	}

	return pem.EncodeToMemory(&pem.Block{Type: keyType + " KEY", Bytes: encoded}), nil
}
