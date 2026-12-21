/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"fmt"
	"testing"

	"github.com/IBM/idemix/bccsp/types"
	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/msp"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/memory"
)

// TestDeserializeRejectsEIDExtension checks that the provider accepts its own standard
// identities and rejects an identity whose proof carries the EID extension.
func TestDeserializeRejectsEIDExtension(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	conf, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	backend, err := memory.NewDriver().NewKVS(t.Context(), driver.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(backend, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	p, err := NewProviderWithKVS(conf, kvss, nil)
	require.NoError(t, err)

	standard, _, err := p.Identity(t.Context())
	require.NoError(t, err)
	_, err = p.Deserialize(standard, true)
	require.NoError(t, err, "a standard identity is accepted")

	// Build the same identity as Identity does, but sign its proof with the EID extension.
	nymKey, err := p.Csp.KeyDeriv(p.userKey, &types.IdemixNymKeyDerivationOpts{IssuerPK: p.IssuerPublicKey})
	require.NoError(t, err)
	nymPublicKey, err := nymKey.PublicKey()
	require.NoError(t, err)
	proof, err := p.Csp.Sign(p.userKey, nil, &types.IdemixSignerOpts{
		Credential: p.conf.Signer.Cred,
		Nym:        nymKey,
		IssuerPK:   p.IssuerPublicKey,
		Attributes: []types.IdemixAttribute{
			{Type: types.IdemixBytesAttribute},
			{Type: types.IdemixIntAttribute},
			{Type: types.IdemixHiddenAttribute},
			{Type: types.IdemixHiddenAttribute},
		},
		RhIndex:  RHIndex,
		EidIndex: EIDIndex,
		CRI:      p.conf.Signer.CredentialRevocationInformation,
		SigType:  types.EidNymRhNym,
	})
	require.NoError(t, err)
	role := &msppb.MSPRole{MspIdentifier: p.Name, Role: msppb.MSPRole_MEMBER}
	if CheckRole(int(p.conf.Signer.Role), ADMIN) {
		role.Role = msppb.MSPRole_ADMIN
	}
	ou := &msppb.OrganizationUnit{
		MspIdentifier:                p.Name,
		OrganizationalUnitIdentifier: p.conf.Signer.OrganizationalUnitIdentifier,
		CertifiersIdentifier:         p.IssuerPublicKey.SKI(),
	}
	id := &MSPIdentity{NymPublicKey: nymPublicKey, Idemix: p.Idemix, Role: role, OU: ou, AssociationProof: proof}
	withEID, err := id.Serialize()
	require.NoError(t, err)

	_, err = p.Deserialize(withEID, true)
	require.ErrorContains(t, err, "cannot deserialize, invalid identity", "an identity with the EID extension is rejected")
}

// TestProviderString checks that a provider names itself by the hash of its issuer public key.
func TestProviderString(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	conf, err := msp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	backend, err := memory.NewDriver().NewKVS(t.Context(), driver.StoreSpec{})
	require.NoError(t, err)
	kvss, err := kvs.New(backend, "", kvs.DefaultCacheSize)
	require.NoError(t, err)
	p, err := NewProviderWithKVS(conf, kvss, nil)
	require.NoError(t, err)

	require.NotEmpty(t, p.conf.Ipk)
	require.Equal(t, fmt.Sprintf("Idemix Provider [%s]", logging.SHA256Base64(p.conf.Ipk)), p.String())
}
