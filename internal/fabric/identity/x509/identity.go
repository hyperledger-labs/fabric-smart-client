/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/x509"
	"encoding/pem"
	"os"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	vx509 "github.com/hyperledger-labs/fabric-smart-client/internal/view/id/x509"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

func Serialize(mspID, certPath string) ([]byte, error) {
	raw, err := readPemFile(certPath)
	if err != nil {
		return nil, err
	}
	return SerializeRaw(mspID, raw)
}

func SerializeRaw(mspID string, raw []byte) ([]byte, error) {
	cert, err := getCertFromPem(raw)
	if err != nil {
		return nil, err
	}

	pb := &pem.Block{Bytes: cert.Raw, Type: "CERTIFICATE"}
	pemBytes := pem.EncodeToMemory(pb)
	if pemBytes == nil {
		return nil, errors.New("encoding of identity failed")
	}

	// We serialize identities by prepending the MSPID and appending the ASN.1 DER content of the cert
	sID := &msppb.SerializedIdentity{Mspid: mspID, IdBytes: pemBytes}
	idBytes, err := proto.Marshal(sID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal a SerializedIdentity structure for identity %s", mspID)
	}

	return idBytes, nil
}

func SerializeFromMSP(mspID, path string) ([]byte, error) {
	msp, err := LoadVerifyingMSPAt(path, mspID, BCCSPType)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to load msp at [%s:%s]", mspID, path)
	}
	certRaw, err := LoadLocalMSPSignerCert(path)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to load certificate at [%s:%s]", mspID, path)
	}
	serRaw, err := SerializeRaw(mspID, certRaw)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed to generate msp serialization at [%s:%s]", mspID, path)
	}
	id, err := msp.DeserializeIdentity(serRaw)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to deserialize certificate at [%s:%s]", mspID, path)
	}
	return id.Serialize()
}

func readFile(file string) ([]byte, error) {
	fileCont, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.Wrapf(err, "could not read file %s", file)
	}

	return fileCont, nil
}

func readPemFile(file string) ([]byte, error) {
	bytes, err := readFile(file)
	if err != nil {
		return nil, errors.Wrapf(err, "reading from file %s failed", file)
	}

	b, _ := pem.Decode(bytes)
	if b == nil { // TODO: also check that the type is what we expect (cert vs key..)
		return nil, errors.Errorf("no pem content for file %s", file)
	}

	return bytes, nil
}

func getCertFromPem(idBytes []byte) (*x509.Certificate, error) {
	if idBytes == nil {
		return nil, errors.New("getCertFromPem error: nil idBytes")
	}

	// Decode the pem bytes
	pemCert, _ := pem.Decode(idBytes)
	if pemCert == nil {
		return nil, errors.Errorf("getCertFromPem error: could not decode pem bytes [%v]", idBytes)
	}

	// get a cert
	var cert *x509.Certificate
	cert, err := x509.ParseCertificate(pemCert.Bytes)
	if err != nil {
		return nil, errors.Wrap(err, "getCertFromPem error: failed to parse x509 cert")
	}

	return cert, nil
}

// NewIdentityFromBytes parses raw as a serialized MSP identity whose IdBytes
// hold a PEM public key or certificate, and returns raw with a verifier for
// that key. A key that [sig.NewVerifier] does not support is an error.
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
