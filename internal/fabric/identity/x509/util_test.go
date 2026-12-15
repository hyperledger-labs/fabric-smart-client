/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
)

// NewSigner returns a serialized identity holding a fresh P-256 public key,
// with a signer and a verifier for that key.
func NewSigner() (view.Identity, view.Signer, view.Verifier, error) {
	sk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	skRaw, err := PemEncodeKey(sk)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed marshalling private key")
	}
	pkRaw, err := PemEncodeKey(sk.Public())
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed marshalling public key")
	}
	idRaw, err := proto.Marshal(&msppb.SerializedIdentity{IdBytes: pkRaw})
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed marshalling msp serialized identity")
	}
	signer, err := sig.NewSigner(skRaw)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed creating signer")
	}
	verifier, err := sig.NewVerifier(sk.Public())
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "failed creating verifier")
	}

	return idRaw, signer, verifier, nil
}

func TestReadPemFile_InvalidPEMContent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := filepath.Join(dir, "bad.pem")
	require.NoError(t, os.WriteFile(f, []byte("not pem content"), 0o644))
	_, err := readPemFile(f)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no pem content")
}

func TestReadFile_NonExistent(t *testing.T) {
	t.Parallel()
	_, err := readFile("/nonexistent/file.txt")
	require.Error(t, err)
}

func TestReadPemFile_Success(t *testing.T) {
	t.Parallel()
	raw, err := readPemFile(filepath.Join("testdata", "msp", "signcerts", "auditor.org1.example.com-cert.pem"))
	require.NoError(t, err)
	require.NotEmpty(t, raw)
}
