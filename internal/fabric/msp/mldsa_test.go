/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package msp

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/hyperledger/fabric-lib-go/bccsp/factory"
	"github.com/hyperledger/fabric-lib-go/bccsp/utils"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const (
	testAlgECDSA = "ecdsa"
	testAlgMLDSA = "mldsa"
	testMLDSAMSP = "MLDSAMSP"
)

// TestMLDSASigningIdentity covers a v3 MSP whose leaf identity is ML-DSA,
// under both an ML-DSA and an ECDSA CA: setup succeeds, Sign/Verify
// round-trip over the full message (not a digest), and the identity
// deserializes and validates.
func TestMLDSASigningIdentity(t *testing.T) {
	t.Parallel()
	for _, caAlg := range []string{testAlgECDSA, testAlgMLDSA} {
		t.Run(caAlg+" CA", func(t *testing.T) {
			t.Parallel()
			pki := newTestPKI(t, caAlg, testAlgMLDSA)

			mspInst, err := newBccspMsp(MSPv3_0, factory.GetDefault())
			require.NoError(t, err)
			conf := pki.fabricConfig()
			conf.SigningIdentity = pki.signingIdentity(t)
			require.NoError(t, mspInst.Setup(toMSPConfig(t, conf)))

			signer, err := mspInst.GetDefaultSigningIdentity()
			require.NoError(t, err)
			msg := []byte("hello world")
			sig, err := signer.Sign(msg)
			require.NoError(t, err)

			// ML-DSA signs the full message, not its digest.
			pub, ok := pki.leafKey.Public().(*mldsa.PublicKey)
			require.True(t, ok)
			require.NoError(t, mldsa.Verify(pub, msg, sig, nil))

			id, err := mspInst.DeserializeIdentity(serializedIdentity(t, testMLDSAMSP, pki.leafPEM))
			require.NoError(t, err)
			require.NoError(t, mspInst.Validate(id))
			require.NoError(t, id.Verify(msg, sig))
			require.Error(t, id.Verify([]byte("tampered"), sig))
		})
	}
}

// TestMLDSACAWithECDSALeaf proves that an ML-DSA CA can certify an ECDSA
// leaf: sanitizeCert (mspimpl.go) only sanitizes certs signed with ECDSA
// (isECDSASignedCert / sanitizeECDSASignedCert, cert.go), so an
// ML-DSA-signed cert is left untouched and the leaf still validates.
func TestMLDSACAWithECDSALeaf(t *testing.T) {
	t.Parallel()
	pki := newTestPKI(t, testAlgMLDSA, testAlgECDSA)

	mspInst, err := newBccspMsp(MSPv3_0, factory.GetDefault())
	require.NoError(t, err)
	require.NoError(t, mspInst.Setup(toMSPConfig(t, pki.fabricConfig())))

	id, err := mspInst.DeserializeIdentity(serializedIdentity(t, testMLDSAMSP, pki.leafPEM))
	require.NoError(t, err)
	require.NoError(t, mspInst.Validate(id))
}

// TestECDSACAWithMLDSALeafSanitization pins the call site the reviewer
// flagged: a certificate carrying an ML-DSA leaf key, issued by an
// ECDSA CA, is itself ECDSA-signed (the CA signs it with its own key),
// so isECDSASignedCert (cert.go) keys off the certificate's own
// signature algorithm, never off the leaf key's algorithm. sanitizeCert
// (mspimpl.go) must therefore still fix a high-S signature on such a
// leaf; if the guard there is narrowed to also require
// cert.PublicKeyAlgorithm != x509.MLDSA, this test fails.
func TestECDSACAWithMLDSALeafSanitization(t *testing.T) {
	t.Parallel()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ca", Organization: []string{testMLDSAMSP}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign,
		SubjectKeyId:          []byte{1, 2, 3, 4},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)
	issuer := &testIssuer{cert: caCert, key: caKey}

	mspInst, err := newBccspMsp(MSPv3_0, factory.GetDefault())
	require.NoError(t, err)
	conf := &msppb.FabricMSPConfig{
		Name:      testMLDSAMSP,
		RootCerts: [][]byte{pemCert(caDER)},
		Admins:    [][]byte{newTestLeaf(t, issuer, newTestKey(t, testAlgECDSA), "admin")},
	}
	require.NoError(t, mspInst.Setup(toMSPConfig(t, conf)))

	// Generate ML-DSA leaves signed by the ECDSA CA until one carries a
	// high-S signature; ECDSA signing uses a random per-signature
	// nonce, so this is expected to take only a couple of iterations.
	// Bounded so a change in the signing code can't hang the test.
	const maxAttempts = 64
	var leafCert *x509.Certificate
	for i := 0; i < maxAttempts && leafCert == nil; i++ {
		block, _ := pem.Decode(newTestLeaf(t, issuer, newTestKey(t, testAlgMLDSA), "leaf"))
		candidate, err := x509.ParseCertificate(block.Bytes)
		require.NoError(t, err)
		require.True(t, isECDSASignedCert(candidate))

		_, s, err := utils.UnmarshalECDSASignature(candidate.Signature)
		require.NoError(t, err)
		lowS, err := utils.IsLowS(&caKey.PublicKey, s)
		require.NoError(t, err)
		if !lowS {
			leafCert = candidate
		}
	}
	require.NotNil(t, leafCert, "did not produce a high-S signature in %d attempts", maxAttempts)

	sanitized, err := mspInst.(*bccspmsp).sanitizeCert(leafCert)
	require.NoError(t, err)
	require.NotEqual(t, leafCert.Signature, sanitized.Signature)

	_, s, err := utils.UnmarshalECDSASignature(sanitized.Signature)
	require.NoError(t, err)
	lowS, err := utils.IsLowS(&caKey.PublicKey, s)
	require.NoError(t, err)
	require.True(t, lowS)
}

// TestMLDSARejectedPreV3 covers a pre-v3 MSP whose leaf identity is
// ML-DSA: setupV3 is the only internalSetupFunc that adds x509.MLDSA to
// supportedPublicKeyAlgorithms (mspimplsetup.go), so an earlier version
// must reject the identity in Validate.
func TestMLDSARejectedPreV3(t *testing.T) {
	t.Parallel()
	for _, version := range []MSPVersion{MSPv1_0, MSPv1_4_3} {
		t.Run(fmt.Sprintf("version %d", version), func(t *testing.T) {
			t.Parallel()
			pki := newTestPKI(t, testAlgECDSA, testAlgMLDSA)

			mspInst, err := newBccspMsp(version, factory.GetDefault())
			require.NoError(t, err)
			require.NoError(t, mspInst.Setup(toMSPConfig(t, pki.fabricConfig())))

			id, err := mspInst.DeserializeIdentity(serializedIdentity(t, testMLDSAMSP, pki.leafPEM))
			require.NoError(t, err)
			require.Error(t, mspInst.Validate(id))
		})
	}
}

type testPKI struct {
	caPEM    []byte
	adminPEM []byte
	leafPEM  []byte
	leafKey  crypto.Signer
}

type testIssuer struct {
	cert *x509.Certificate
	key  crypto.Signer
}

// newTestPKI creates a root CA of caAlg, an ECDSA admin, and a leaf
// identity of leafAlg, all issued by that CA.
func newTestPKI(t *testing.T, caAlg, leafAlg string) *testPKI {
	t.Helper()
	caKey := newTestKey(t, caAlg)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ca", Organization: []string{testMLDSAMSP}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign,
		SubjectKeyId:          []byte{1, 2, 3, 4},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	issuer := &testIssuer{cert: caCert, key: caKey}
	leafKey := newTestKey(t, leafAlg)
	return &testPKI{
		caPEM:    pemCert(caDER),
		adminPEM: newTestLeaf(t, issuer, newTestKey(t, testAlgECDSA), "admin"),
		leafPEM:  newTestLeaf(t, issuer, leafKey, "leaf"),
		leafKey:  leafKey,
	}
}

func (p *testPKI) fabricConfig() *msppb.FabricMSPConfig {
	return &msppb.FabricMSPConfig{
		Name:      testMLDSAMSP,
		RootCerts: [][]byte{p.caPEM},
		Admins:    [][]byte{p.adminPEM},
	}
}

func (p *testPKI) signingIdentity(t *testing.T) *msppb.SigningIdentityInfo {
	t.Helper()
	keyDER, err := x509.MarshalPKCS8PrivateKey(p.leafKey)
	require.NoError(t, err)
	return &msppb.SigningIdentityInfo{
		PublicSigner: p.leafPEM,
		PrivateSigner: &msppb.KeyInfo{
			KeyIdentifier: "leaf",
			KeyMaterial:   pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		},
	}
}

func toMSPConfig(t *testing.T, conf *msppb.FabricMSPConfig) *msppb.MSPConfig {
	t.Helper()
	raw, err := proto.Marshal(conf)
	require.NoError(t, err)
	return &msppb.MSPConfig{Type: int32(FABRIC), Config: raw}
}

func serializedIdentity(t *testing.T, mspID string, certPEM []byte) []byte {
	t.Helper()
	raw, err := proto.Marshal(&msppb.SerializedIdentity{Mspid: mspID, IdBytes: certPEM})
	require.NoError(t, err)
	return raw
}

func newTestKey(t *testing.T, alg string) crypto.Signer {
	t.Helper()
	if alg == testAlgMLDSA {
		key, err := mldsa.GenerateKey(mldsa.MLDSA65())
		require.NoError(t, err)
		return key
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return key
}

func newTestLeaf(t *testing.T, issuer *testIssuer, key crypto.Signer, cn string) []byte {
	t.Helper()
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn, Organization: []string{testMLDSAMSP}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer.cert, key.Public(), issuer.key)
	require.NoError(t, err)
	return pemCert(der)
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
