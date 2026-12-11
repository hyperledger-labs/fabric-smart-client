/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package msp

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/hyperledger/fabric-lib-go/bccsp"
	"github.com/hyperledger/fabric-lib-go/bccsp/factory"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
)

// recordLogs replaces the package logger *logger for t and returns the
// recorder.
func recordLogs(t *testing.T, logger *logging.Logger) *loggingtest.Recorder {
	t.Helper()
	l, r := loggingtest.NewTestLogger(t)
	old := *logger
	*logger = l
	t.Cleanup(func() { *logger = old })
	return r
}

// TestVerifyInvalidSignature checks that an invalid signature returns an error
// naming the certificate and logs nothing above Debug: anyone can send a bad
// signature, so the caller decides whether to report it.
func TestVerifyInvalidSignature(t *testing.T) { //nolint:paralleltest // swaps the package logger
	logs := recordLogs(t, &mspIdentityLogger)
	bccspDefault := factory.GetDefault()
	mspImpl, err := newBccspMsp(MSPv3_0, bccspDefault)
	require.NoError(t, err)
	mspImpl.(*bccspmsp).cryptoConfig = &msppb.FabricCryptoConfig{
		SignatureHashFamily:            "SHA2",
		IdentityIdentifierHashFunction: "SHA256",
	}
	der, _ := pem.Decode([]byte(ed25519Pem))
	cert, err := x509.ParseCertificate(der.Bytes)
	require.NoError(t, err)
	pk, err := bccspDefault.KeyImport(cert, &bccsp.X509PublicKeyImportOpts{Temporary: true})
	require.NoError(t, err)
	id, err := newIdentity(cert, pk, mspImpl.(*bccspmsp))
	require.NoError(t, err)

	err = id.Verify([]byte("TEST"), make([]byte, ed25519.SignatureSize))

	require.ErrorContains(t, err, "signature is invalid for certificate subject ["+cert.Subject.String()+"]")
	for _, e := range logs.Entries() {
		assert.Contains(t, e, " DEBU ", "only Debug lines expected")
	}
}

// TestValidateIdentityFailureIsReturnedNotLogged checks that a failed identity
// validation returns an error naming the certificate and logs nothing above
// Debug.
func TestValidateIdentityFailureIsReturnedNotLogged(t *testing.T) { //nolint:paralleltest // swaps the package logger
	// testdata/nodeous2 enables NodeOUs, but its signing identity has none.
	thisMSP := getLocalMSPWithVersion(t, "testdata/nodeous2", MSPv1_4_3)
	id, err := thisMSP.GetDefaultSigningIdentity()
	require.NoError(t, err)
	logs := recordLogs(t, &mspLogger)

	err = id.Validate()

	require.ErrorContains(t, err, "certificate subject [CN=peer0,")
	require.ErrorContains(t, err, "could not validate identity's OUs")
	for _, e := range logs.Entries() {
		assert.Contains(t, e, " DEBU ", "only Debug lines expected")
	}
}
