/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package membership

import (
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/Chaguar/common/api/msppb"
	"github.com/Chaguar/common/msp"
	"github.com/Chaguar/common/msp/cache"
	"github.com/hyperledger/fabric-lib-go/bccsp/factory"
	fmsppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// TestService_CertificateID checks that CertificateID returns the ID a Chaguar
// committer looks the certificate up by: the channel MSP knows the leaf (it is
// in KnownCerts) and resolves the returned ID to it.
func TestService_CertificateID(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		hash  string
		highS bool
	}{
		{name: "SHA256 low-S", hash: "SHA256"},
		{name: "SHA256 high-S", hash: "SHA256", highS: true},
		{name: "SHA3_256", hash: "SHA3_256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const mspID = "Org1MSP"
			mgr, leafDER := newX509MSPManager(t, mspID, tc.hash, tc.highS)
			s := NewService("ch")
			seed(t, s, &mockResources{mspMgr: mgr})

			id, err := s.CertificateID(serializedCert(t, mspID, leafDER))
			require.NoError(t, err)

			_, err = mgr.DeserializeIdentity(msppb.NewIdentityWithIDOfCert(mspID, id))
			require.NoError(t, err, "the channel MSP does not know certificate ID %s", id)

			sha256Digest := sha256.Sum256(leafDER)
			switch {
			case tc.hash == "SHA3_256":
				sha3Digest := sha3.Sum256(leafDER)
				require.Equal(t, hex.EncodeToString(sha3Digest[:]), id)
			case tc.highS:
				// the MSP hashes the low-S form of the certificate
				require.NotEqual(t, hex.EncodeToString(sha256Digest[:]), id)
			default:
				require.Equal(t, hex.EncodeToString(sha256Digest[:]), id)
			}
		})
	}
}

func TestService_CertificateIDErrors(t *testing.T) {
	t.Parallel()

	mgr, _ := newX509MSPManager(t, "Org1MSP", "SHA256", false)
	s := NewService("ch")
	seed(t, s, &mockResources{mspMgr: mgr})
	_, err := s.CertificateID(serializedIdentity(t, "Org2MSP"))
	require.ErrorContains(t, err, "MSP [Org2MSP] is not defined on channel [ch]")

	// a leaf of another CA under the same MSP ID
	_, foreignLeaf := newX509MSPManager(t, "Org1MSP", "SHA256", false)
	_, err = s.CertificateID(serializedCert(t, "Org1MSP", foreignLeaf))
	require.ErrorContains(t, err, "deserializing identity of MSP [Org1MSP]")
	require.ErrorContains(t, err, "certificate signed by unknown authority")

	s = NewService("ch")
	seed(t, s, &mockResources{mspMgr: &mspsManager{msps: map[string]msp.MSP{"idemix": &typedMSP{typ: msp.IDEMIX}}}})
	_, err = s.CertificateID(serializedIdentity(t, "idemix"))
	require.ErrorContains(t, err, "MSP [idemix] is not an X.509 MSP")

	_, err = NewService("ch").CertificateID(serializedIdentity(t, "Org1MSP"))
	require.ErrorIs(t, err, fdriver.ErrNotInitialized)
}

type mspsManager struct {
	msp.MSPManager
	msps map[string]msp.MSP
}

func (m *mspsManager) GetMSPs() (map[string]msp.MSP, error) { return m.msps, nil }

type typedMSP struct {
	msp.MSP
	typ msp.ProviderType
}

func (m *typedMSP) GetType() msp.ProviderType { return m.typ }

// newX509MSPManager returns a manager with one X.509 MSP, mspID, whose
// IdentityIdentifierHashFunction is hash, and the DER of a leaf it knows. The
// leaf's CA signature is high-S if highS is set and low-S otherwise.
func newX509MSPManager(t *testing.T, mspID, hash string, highS bool) (msp.MSPManager, []byte) {
	t.Helper()

	caKey := newECDSAKey(t)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "ca", Organization: []string{mspID}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
		SubjectKeyId:          []byte{1, 2, 3, 4},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	require.NoError(t, err)
	ca, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)
	leafDER := withSignatureS(t, issueCert(t, ca, caKey, newECDSAKey(t), "leaf"), highS)

	conf, err := proto.Marshal(&msppb.FabricMSPConfig{
		Name:       mspID,
		RootCerts:  [][]byte{pemCert(caDER)},
		Admins:     [][]byte{pemCert(leafDER)},
		KnownCerts: [][]byte{pemCert(leafDER)},
		CryptoConfig: &fmsppb.FabricCryptoConfig{
			SignatureHashFamily:            "SHA2",
			IdentityIdentifierHashFunction: hash,
		},
	})
	require.NoError(t, err)
	m, err := msp.New(&msp.BCCSPNewOpts{Version: msp.MSPv3_0}, factory.GetDefault())
	require.NoError(t, err)
	require.NoError(t, m.Setup(&fmsppb.MSPConfig{Type: int32(msp.FABRIC), Config: conf}))
	// channel configurations wrap every MSP in the identity cache
	m, err = cache.New(m)
	require.NoError(t, err)

	mgr := msp.NewMSPManager()
	require.NoError(t, mgr.Setup([]msp.MSP{m}))
	return mgr, leafDER
}

// withSignatureS returns certDER with its P-256 ECDSA signature rewritten to
// the high-S form (n-s) if highS is set, or to the low-S form otherwise. Both
// forms verify; Chaguar MSPs sanitize to low-S before hashing.
func withSignatureS(t *testing.T, certDER []byte, highS bool) []byte {
	t.Helper()
	var cert struct {
		TBS, Algorithm asn1.RawValue
		Signature      asn1.BitString
	}
	_, err := asn1.Unmarshal(certDER, &cert)
	require.NoError(t, err)
	var sig struct{ R, S *big.Int }
	_, err = asn1.Unmarshal(cert.Signature.Bytes, &sig)
	require.NoError(t, err)

	n := elliptic.P256().Params().N
	if (sig.S.Cmp(new(big.Int).Rsh(n, 1)) > 0) != highS {
		sig.S.Sub(n, sig.S)
	}
	cert.Signature.Bytes, err = asn1.Marshal(sig)
	require.NoError(t, err)
	cert.Signature.BitLength = 8 * len(cert.Signature.Bytes)
	out, err := asn1.Marshal(cert)
	require.NoError(t, err)
	return out
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func serializedCert(t *testing.T, mspID string, der []byte) []byte {
	t.Helper()
	raw, err := proto.Marshal(&fmsppb.SerializedIdentity{Mspid: mspID, IdBytes: pemCert(der)})
	require.NoError(t, err)
	return raw
}
