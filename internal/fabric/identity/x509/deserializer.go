/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"fmt"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	vx509 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

type Deserializer struct{}

func (*Deserializer) DeserializeVerifier(raw []byte) (view.Verifier, error) {
	si := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(raw, si)
	if err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal to msp.SerializedIdentity{}")
	}
	genericPublicKey, err := vx509.PemDecodeKey(si.IdBytes)
	if err != nil {
		return nil, errors.Wrap(err, "failed parsing received public key")
	}
	verifier, err := sig.NewVerifier(genericPublicKey)
	if err != nil {
		return nil, errors.Wrap(err, "failed creating verifier")
	}

	return verifier, nil
}

func (*Deserializer) DeserializeSigner(_ []byte) (view.Signer, error) {
	return nil, errors.New("not supported")
}

func (*Deserializer) Info(raw, _ []byte) (string, error) {
	si := &msppb.SerializedIdentity{}
	err := proto.Unmarshal(raw, si)
	if err != nil {
		return "", err
	}
	cert, err := PemDecodeCert(si.IdBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("MSP.x509: [%s][%s][%s]", view.Identity(raw).UniqueID(), si.Mspid, cert.Subject.CommonName), nil
}

func (*Deserializer) String() string {
	return "Generic X509 Verifier Deserializer"
}
