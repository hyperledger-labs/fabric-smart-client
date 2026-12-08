/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"testing"

	bccsp "github.com/IBM/idemix/bccsp/types"
	m "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"

	fabricmsp "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/msp"
	mem "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/memory"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// TestDeserializeRejectsEIDExtension checks that the provider accepts its own standard
// identities and rejects an identity whose proof carries the EID extension.
func TestDeserializeRejectsEIDExtension(t *testing.T) { //nolint:paralleltest // idemix key import races inside fabric-amcl
	conf, err := fabricmsp.GetLocalMspConfigWithType("./testdata/idemix", nil, "idemix", "idemix")
	require.NoError(t, err)
	backend, err := mem.NewDriver().NewKVS(t.Context(), "")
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
	nymKey, err := p.Csp.KeyDeriv(p.userKey, &bccsp.IdemixNymKeyDerivationOpts{IssuerPK: p.IssuerPublicKey})
	require.NoError(t, err)
	nymPublicKey, err := nymKey.PublicKey()
	require.NoError(t, err)
	proof, err := p.Csp.Sign(p.userKey, nil, &bccsp.IdemixSignerOpts{
		Credential: p.conf.Signer.Cred,
		Nym:        nymKey,
		IssuerPK:   p.IssuerPublicKey,
		Attributes: []bccsp.IdemixAttribute{
			{Type: bccsp.IdemixBytesAttribute},
			{Type: bccsp.IdemixIntAttribute},
			{Type: bccsp.IdemixHiddenAttribute},
			{Type: bccsp.IdemixHiddenAttribute},
		},
		RhIndex:  RHIndex,
		EidIndex: EIDIndex,
		CRI:      p.conf.Signer.CredentialRevocationInformation,
		SigType:  bccsp.EidNymRhNym,
	})
	require.NoError(t, err)
	role := &m.MSPRole{MspIdentifier: p.Name, Role: m.MSPRole_MEMBER}
	if CheckRole(int(p.conf.Signer.Role), ADMIN) {
		role.Role = m.MSPRole_ADMIN
	}
	ou := &m.OrganizationUnit{
		MspIdentifier:                p.Name,
		OrganizationalUnitIdentifier: p.conf.Signer.OrganizationalUnitIdentifier,
		CertifiersIdentifier:         p.IssuerPublicKey.SKI(),
	}
	id, err := NewMSPIdentityWithVerType(p.Idemix, nymPublicKey, role, ou, proof, p.VerType)
	require.NoError(t, err)
	withEID, err := id.Serialize()
	require.NoError(t, err)

	_, err = p.Deserialize(withEID, true)
	require.ErrorContains(t, err, "cannot deserialize, invalid identity", "an identity with the EID extension is rejected")
}
