/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix_test

import (
	"testing"

	math "github.com/IBM/mathlib"
	m "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/msp/idemix"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/msp"
)

func TestMSPIdentityMethods(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	id := &idemix.MSPIdentity{
		ID: &msp.IdentityIdentifier{Mspid: "test-msp"},
		OU: &m.OrganizationUnit{
			OrganizationalUnitIdentifier: "test-ou",
			CertifiersIdentifier:         []byte("cert"),
		},
		Role: &m.MSPRole{
			Role: m.MSPRole_ADMIN,
		},
		Idemix: &idemix.Idemix{Name: "idemix-msp"},
	}

	// The MSP identifier is the MSP's name, not the identity's Mspid.
	require.Equal(t, "idemix-msp", id.GetMSPIdentifier())

	cryptoProvider, err := idemix.NewBCCSP(math.FP256BN_AMCL)
	require.NoError(t, err)

	// Sign fails without a user key.
	sigIDWithCSP := &idemix.MSPSigningIdentity{
		MSPIdentity: &idemix.MSPIdentity{
			Idemix: &idemix.Idemix{Csp: cryptoProvider},
		},
	}
	_, err = sigIDWithCSP.Sign([]byte("msg"))
	require.Error(t, err)
}

func TestNymSignatureVerifier_Verify(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	csp, err := idemix.NewBCCSP(math.BN254)
	require.NoError(t, err)

	v := &idemix.NymSignatureVerifier{
		CSP: csp,
	}
	err = v.Verify(nil, nil)
	require.Error(t, err)
}
