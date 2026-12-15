/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"path/filepath"
	"testing"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestSerialize(t *testing.T) {
	t.Parallel()
	certPath := filepath.Join("testdata", "msp", "signcerts", "auditor.org1.example.com-cert.pem")
	raw, err := Serialize("apple", certPath)
	require.NoError(t, err)
	require.NotEmpty(t, raw)

	si := &msppb.SerializedIdentity{}
	require.NoError(t, proto.Unmarshal(raw, si))
	require.Equal(t, "apple", si.Mspid)
}

func TestSerialize_InvalidPath(t *testing.T) {
	t.Parallel()
	_, err := Serialize("apple", "/nonexistent/path/cert.pem")
	require.Error(t, err)
}

func TestSerializeRaw(t *testing.T) {
	t.Parallel()
	_, certPEM := generateSelfSignedCert(t)
	raw, err := SerializeRaw("testmsp", certPEM)
	require.NoError(t, err)
	require.NotEmpty(t, raw)
}

func TestSerializeRaw_InvalidPEM(t *testing.T) {
	t.Parallel()
	_, err := SerializeRaw("testmsp", []byte("not a cert"))
	require.Error(t, err)
}

func TestSerializeRaw_NilBytes(t *testing.T) {
	t.Parallel()
	_, err := SerializeRaw("testmsp", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "nil idBytes")
}

func TestGetCertFromPem_Errors(t *testing.T) {
	t.Parallel()
	_, err := getCertFromPem(nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "nil idBytes")

	_, err = getCertFromPem([]byte("not pem"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "could not decode pem bytes")

	badCert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("bad der")})
	_, err = getCertFromPem(badCert)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to parse x509 cert")
}

func TestNewIdentityFromBytes(t *testing.T) {
	t.Parallel()
	id, signer, err := NewSigner()
	require.NoError(t, err)

	identity, verifier, err := NewIdentityFromBytes(id)
	require.NoError(t, err)
	require.Equal(t, id, identity)

	msg := []byte("test message")
	sig, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.Verify(msg, sig))
	require.ErrorContains(t, verifier.Verify([]byte("different"), sig), "signature not valid")
}

func TestNewIdentityFromBytes_Errors(t *testing.T) {
	t.Parallel()
	_, _, err := NewIdentityFromBytes([]byte("garbage"))
	require.ErrorContains(t, err, "failed unmarshalling to msp serialized identity")

	_, _, err = NewIdentityFromBytes(serializeIdentity(t, "msp1", []byte("not pem")))
	require.ErrorContains(t, err, "failed parsing received public key")
}

func TestNewIdentityFromBytes_PrivateKey(t *testing.T) {
	t.Parallel()
	// A private key decodes, but sig.NewVerifier takes only public keys.
	sk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	skPEM, err := PemEncodeKey(sk)
	require.NoError(t, err)
	si := serializeIdentity(t, "msp1", skPEM)

	_, _, err = NewIdentityFromBytes(si)
	require.ErrorContains(t, err, "failed creating verifier")
}
