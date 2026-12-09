/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package x509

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
	"strings"
	"testing"
	"time"

	"github.com/hyperledger/fabric-lib-go/bccsp"
	"github.com/hyperledger/fabric-lib-go/bccsp/sw"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/config"
	mspdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/driver/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/msp"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/signature"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/signature/signaturetest"
)

// writeMLDSASignerMSP writes signcerts/ and keystore/ for an ML-DSA signer
// under dir, as a PKCS#11 BCCSP would be pointed at.
func writeMLDSASignerMSP(t *testing.T, dir string) {
	t.Helper()
	certPEM, keyPEM := signaturetest.NewKeyPair(t, signaturetest.MLDSA65)

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "signcerts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "signcerts", "cert.pem"), certPEM, 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "keystore"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "keystore", "key.pem"), keyPEM, 0o644))
}

func testDeserializeVerifierAlg(t *testing.T, alg string) {
	t.Helper()
	certPEM, keyPEM := signaturetest.NewKeyPair(t, alg)
	raw := serializeIdentity(t, "Org1MSP", certPEM)

	s, err := signature.NewSigner(keyPEM)
	require.NoError(t, err)
	msg := []byte("msp verifier roundtrip " + alg)
	sig, err := s.Sign(msg)
	require.NoError(t, err)

	des := &Deserializer{}
	v, err := des.DeserializeVerifier(raw)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, sig))

	p := &Provider{}
	v, err = p.DeserializeVerifier(raw)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, sig))

	_, v, err = NewIdentityFromBytes(raw)
	require.NoError(t, err)
	require.NoError(t, v.Verify(msg, sig))
}

func TestDeserializeVerifierMLDSA(t *testing.T) {
	t.Parallel()
	testDeserializeVerifierAlg(t, signaturetest.MLDSA65)
}

func TestDeserializeVerifierECDSAUnchanged(t *testing.T) {
	t.Parallel()
	testDeserializeVerifierAlg(t, signaturetest.ECDSA)
}

func TestGetSigningIdentityPKCS11RefusesMLDSA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeMLDSASignerMSP(t, dir)

	_, err := GetSigningIdentity(dir, "", "Org1MSP", &config.BCCSP{Default: "PKCS11", PKCS11: &config.PKCS11{}})
	require.Error(t, err)
	require.ErrorContains(t, err, "ML-DSA")
	require.ErrorContains(t, err, "SW")
}

// TestNewProviderWithBCCSPConfigPKCS11RefusesMLDSA guards against the
// PKCS#11/ML-DSA refusal being swallowed by the verify-only fallback in
// NewProviderWithBCCSPConfig: GetSigningIdentity (exercised directly above)
// refuses correctly, but buildProvider's caller must not treat that refusal
// like any other buildProvider error and fall back to a non-signing
// identity.
func TestNewProviderWithBCCSPConfigPKCS11RefusesMLDSA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeMLDSASignerMSP(t, dir)

	_, err := NewProviderWithBCCSPConfig(t.Context(), dir, "", "Org1MSP", nil, &config.BCCSP{Default: "PKCS11", PKCS11: &config.PKCS11{}})
	require.Error(t, err)
	require.ErrorContains(t, err, "ML-DSA")
	require.ErrorContains(t, err, "SW")
}

// TestIdentityLoaderLoadPKCS11RefusesMLDSA is the production entry point
// (IdentityLoader.Load) for the same refusal: the signer MSP sits at
// <path>/msp, so the loader's first attempt (at <path>, with no signcerts)
// fails for an unrelated reason and falls through to its second attempt at
// <path>/msp, which must surface the ML-DSA refusal rather than silently
// loading a non-signing identity.
func TestIdentityLoaderLoadPKCS11RefusesMLDSA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mspDir := filepath.Join(dir, "myid", "msp")
	writeMLDSASignerMSP(t, mspDir)

	mCfg := &mspdrivermock.Config{}
	mCfg.TranslatePathStub = func(path string) string { return path }
	mMgr := &mspdrivermock.Manager{}
	mMgr.ConfigReturns(mCfg)
	mMgr.SignerServiceReturns(&mspdrivermock.SignerService{})

	loader := &IdentityLoader{}
	err := loader.Load(t.Context(), mMgr, config.MSP{
		ID:    "myid",
		MSPID: "Org1MSP",
		Path:  filepath.Join(dir, "myid"),
		Opts: map[string]any{
			"bccsp": map[string]any{"Default": "PKCS11"},
		},
	})
	require.Error(t, err)
	require.ErrorContains(t, err, "ML-DSA")
	require.ErrorContains(t, err, "SW")
	require.Equal(t, 0, mMgr.AddMSPCallCount())
}

// TestGetSigningIdentityProductionPath covers the production signing path
// end to end: GetSigningIdentity loads an MSP folder (cacerts/, signcerts/,
// keystore/) through LoadLocalMSPAt under the default SW BCCSP, signs with
// the loaded identity, and the signature verifies through
// Deserializer.DeserializeVerifier on the serialized identity. The CA and
// the leaf each vary independently between ECDSA and ML-DSA: whatever signs
// the leaf cert, sanitizeCert (mspimpl.go) only rewrites a cert signed with
// ECDSA (sanitizeECDSASignedCert, cert.go), so an ML-DSA-signed leaf must
// load untouched.
func TestGetSigningIdentityProductionPath(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		caAlg, leafAlg string
	}{
		{testAlgECDSA, testAlgECDSA},
		{testAlgECDSA, testAlgMLDSA},
		{testAlgMLDSA, testAlgECDSA},
		{testAlgMLDSA, testAlgMLDSA},
	} {
		t.Run(tc.caAlg+" CA, "+tc.leafAlg+" leaf", func(t *testing.T) {
			t.Parallel()
			dir := writeSignerMSPWithCA(t, tc.caAlg, tc.leafAlg)

			signingID, err := GetSigningIdentity(dir, "", "Org1MSP", nil)
			require.NoError(t, err)

			msg := []byte("production signing path " + tc.caAlg + "/" + tc.leafAlg)
			sig, err := signingID.Sign(msg)
			require.NoError(t, err)

			raw, err := signingID.Serialize()
			require.NoError(t, err)

			v, err := (&Deserializer{}).DeserializeVerifier(raw)
			require.NoError(t, err)
			require.NoError(t, v.Verify(msg, sig))
		})
	}
}

// TestGetSigningIdentityAdminMLDSA covers a folder without NodeOUs whose
// admincerts/ holds an ML-DSA certificate (the signer's own leaf cert, as
// cryptogen writes it for a user). MSPv1_0 accepts only ECDSA admin
// certificates, so LoadLocalMSPAt loads such a folder at MSPv3_0; the
// identity signs and verifies.
func TestGetSigningIdentityAdminMLDSA(t *testing.T) {
	t.Parallel()
	dir := writeSignerMSPWithCA(t, testAlgECDSA, testAlgMLDSA)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "admincerts"), 0o755))
	copyFile(t, filepath.Join(dir, "signcerts", "cert.pem"), filepath.Join(dir, "admincerts", "admin.pem"))

	signingID, err := GetSigningIdentity(dir, "", "Org1MSP", nil)
	require.NoError(t, err)
	msg := []byte("ML-DSA admin cert")
	sig, err := signingID.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, signingID.Verify(msg, sig))

	_, err = LoadVerifyingMSPAt(dir, "Org1MSP", BCCSPType)
	require.NoError(t, err)
}

// TestGetSigningIdentityNodeOUsMLDSA covers an ML-DSA folder with a NodeOUs
// config.yaml and no admincerts, as cryptogen writes it with NodeOUs on. The
// version choice ignores config.yaml, so the folder loads at MSPv1_0, and its
// signer signs.
func TestGetSigningIdentityNodeOUsMLDSA(t *testing.T) {
	t.Parallel()
	dir := writeSignerMSPWithCA(t, testAlgMLDSA, testAlgMLDSA)
	ou := func(name string) string {
		return "  " + name + "OUIdentifier:\n    Certificate: cacerts/ca.pem\n    OrganizationalUnitIdentifier: " + strings.ToLower(name) + "\n"
	}
	nodeOUs := "NodeOUs:\n  Enable: true\n" + ou("Client") + ou("Peer") + ou("Admin") + ou("Orderer")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(nodeOUs), 0o644))

	conf, err := msp.GetVerifyingMspConfig(dir, "Org1MSP", BCCSPType)
	require.NoError(t, err)
	require.EqualValues(t, msp.MSPv1_0, localMSPVersion(conf))

	signingID, err := GetSigningIdentity(dir, "", "Org1MSP", nil)
	require.NoError(t, err)
	msg := []byte("ML-DSA with NodeOUs")
	sig, err := signingID.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, signingID.Verify(msg, sig))
}

// TestLocalMSPVersion pins which folders leave MSPv1_0: only those with an
// admin certificate that is not ECDSA.
func TestLocalMSPVersion(t *testing.T) {
	t.Parallel()
	ecdsaDir := writeSignerMSPWithCA(t, testAlgECDSA, testAlgECDSA)
	mldsaDir := writeSignerMSPWithCA(t, testAlgMLDSA, testAlgMLDSA)
	withAdmin := func(dir string) string {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "admincerts"), 0o755))
		copyFile(t, filepath.Join(dir, "signcerts", "cert.pem"), filepath.Join(dir, "admincerts", "admin.pem"))
		return dir
	}
	for name, tc := range map[string]struct {
		dir  string
		want msp.MSPVersion
	}{
		"no admincerts, ML-DSA CA and signer": {mldsaDir, msp.MSPv1_0},
		"ECDSA admin cert":                    {withAdmin(ecdsaDir), msp.MSPv1_0},
		"ML-DSA admin cert":                   {withAdmin(writeSignerMSPWithCA(t, testAlgECDSA, testAlgMLDSA)), msp.MSPv3_0},
	} {
		conf, err := msp.GetVerifyingMspConfig(tc.dir, "Org1MSP", BCCSPType)
		require.NoError(t, err, name)
		require.Equal(t, tc.want, localMSPVersion(conf), name)
	}
}

const (
	testAlgECDSA = "ecdsa"
	testAlgMLDSA = "mldsa"
)

// writeSignerMSPWithCA writes a full local MSP folder (cacerts/, signcerts/,
// keystore/) under a fresh temp dir: a self-issued CA of caAlg, and a leaf
// identity of leafAlg issued by that CA, with the leaf's private key
// imported into the keystore so GetSigningIdentity's read-only BCCSP can
// find it by its public key's SKI.
func writeSignerMSPWithCA(t *testing.T, caAlg, leafAlg string) string {
	t.Helper()
	dir := t.TempDir()

	caKey := genTestKey(t, caAlg)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ca", Organization: []string{"Org1MSP"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	leafKey := genTestKey(t, leafAlg)
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	leafTemplate := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "leaf", Organization: []string{"Org1MSP"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, leafKey.Public(), caKey)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(filepath.Join(dir, "cacerts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cacerts", "ca.pem"), pemCert(caDER), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "signcerts"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "signcerts", "cert.pem"), pemCert(leafDER), 0o644))

	keystoreDir := filepath.Join(dir, "keystore")
	require.NoError(t, os.MkdirAll(keystoreDir, 0o755))
	importSignerKey(t, keystoreDir, leafKey)

	return dir
}

// genTestKey generates a fresh ECDSA (P-256) or ML-DSA (65) private key.
func genTestKey(t *testing.T, alg string) crypto.Signer {
	t.Helper()
	switch alg {
	case testAlgMLDSA:
		key, err := mldsa.GenerateKey(mldsa.MLDSA65())
		require.NoError(t, err)
		return key
	default:
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		return key
	}
}

// importSignerKey imports key into the keystore at keystoreDir as a
// non-ephemeral key, i.e. persisted to disk, keyed by the SKI of its public
// half, the same way LoadLocalMSPAt's own (read-only) BCCSP looks it up.
func importSignerKey(t *testing.T, keystoreDir string, key crypto.Signer) {
	t.Helper()
	ks, err := sw.NewFileBasedKeyStore(nil, keystoreDir, false)
	require.NoError(t, err)
	csp, err := sw.NewDefaultSecurityLevelWithKeystore(ks)
	require.NoError(t, err)

	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	var importOpts bccsp.KeyImportOpts = &bccsp.ECDSAPrivateKeyImportOpts{Temporary: false}
	if _, ok := key.(*mldsa.PrivateKey); ok {
		importOpts = &bccsp.MLDSAPrivateKeyImportOpts{Temporary: false}
	}
	_, err = csp.KeyImport(der, importOpts)
	require.NoError(t, err)
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
