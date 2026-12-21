/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix_test

import (
	"testing"

	"github.com/IBM/mathlib"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/idemix"
)

func TestMSPIdentityMethods(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	id := &idemix.MSPIdentity{
		OU: &msppb.OrganizationUnit{
			OrganizationalUnitIdentifier: "test-ou",
			CertifiersIdentifier:         []byte("cert"),
		},
		Role: &msppb.MSPRole{
			Role: msppb.MSPRole_ADMIN,
		},
		Idemix: &idemix.Idemix{Name: "idemix-msp"},
	}

	// The MSP identifier is the MSP's name.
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
