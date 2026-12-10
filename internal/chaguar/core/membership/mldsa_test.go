/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package membership

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chaguar/common/core/config/configtest"
	"github.com/Chaguar/common/protoutil"
	"github.com/Chaguar/common/tools/configtxgen"
	msp_proto "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
)

// TestService_MLDSAIdentity covers an application org with an ECDSA CA and an
// ML-DSA member. The channel declares no V3_0 capability: Chaguar builds every
// channel MSP at version 3 or later, which accepts ML-DSA. The identity is
// valid on the channel and its verifier checks a signature over the full
// message.
func TestService_MLDSAIdentity(t *testing.T) {
	t.Parallel()
	const mspID = "MLDSAOrgMSP"

	caKey := newECDSAKey(t)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ca", Organization: []string{mspID}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign,
		SubjectKeyId:          []byte{1, 2, 3, 4},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	require.NoError(t, err)
	ca, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	mspDir := t.TempDir()
	writePEM(t, filepath.Join(mspDir, "cacerts", "ca.pem"), caDER)
	writePEM(t, filepath.Join(mspDir, "admincerts", "admin.pem"), issueCert(t, ca, caKey, newECDSAKey(t), "admin"))

	prof := configtxgen.Load(configtxgen.SampleAppChannelEtcdRaftProfile, configtest.GetDevConfigDir())
	prof.Application.Organizations = []*configtxgen.Organization{{
		Name:    "MLDSAOrg",
		ID:      mspID,
		MSPDir:  mspDir,
		MSPType: "bccsp",
		Policies: map[string]*configtxgen.Policy{
			"Readers":     {Type: "Signature", Rule: "OR('" + mspID + ".member')"},
			"Writers":     {Type: "Signature", Rule: "OR('" + mspID + ".member')"},
			"Admins":      {Type: "Signature", Rule: "OR('" + mspID + ".admin')"},
			"Endorsement": {Type: "Signature", Rule: "OR('" + mspID + ".member')"},
		},
	}}
	gb := configtxgen.New(prof).GenesisBlockForChannel("mldsa")

	s := NewService("mldsa")
	require.NoError(t, s.Update(protoutil.ExtractEnvelopeOrPanic(gb, 0)))

	leafKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(t, err)
	id, err := proto.Marshal(&msp_proto.SerializedIdentity{
		Mspid:   mspID,
		IdBytes: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: issueCert(t, ca, caKey, leafKey, "member")}),
	})
	require.NoError(t, err)

	require.NoError(t, s.IsValid(id))

	msg := []byte("hello world")
	sig, err := leafKey.Sign(rand.Reader, msg, crypto.Hash(0))
	require.NoError(t, err)
	v, err := s.GetVerifier(id)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, sig))
	require.Error(t, v.Verify([]byte("tampered"), sig))
}

func newECDSAKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return key
}

func issueCert(t *testing.T, ca *x509.Certificate, caKey, key crypto.Signer, cn string) []byte {
	t.Helper()
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn, Organization: []string{ca.Subject.Organization[0]}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, key.Public(), caKey)
	require.NoError(t, err)
	return der
}

func writePEM(t *testing.T, path string, der []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
}
