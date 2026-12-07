/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"testing"

	m "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
)

func TestRoleGetValue(t *testing.T) {
	t.Parallel()

	require.Equal(t, 1, MEMBER.getValue())
	require.Equal(t, 2, ADMIN.getValue())
	require.Equal(t, 4, CLIENT.getValue())
	require.Equal(t, 8, PEER.getValue())
}

func TestCheckRole(t *testing.T) {
	t.Parallel()

	mask := int(ADMIN | PEER)

	require.True(t, CheckRole(mask, ADMIN))
	require.True(t, CheckRole(mask, PEER))
	require.False(t, CheckRole(mask, MEMBER))
	require.False(t, CheckRole(mask, CLIENT))
}

func TestGetIdemixRoleFromMSPRole(t *testing.T) {
	t.Parallel()

	role := &m.MSPRole{Role: m.MSPRole_ADMIN}
	require.Equal(t, ADMIN.getValue(), GetIdemixRoleFromMSPRole(role))
}

func TestGetIdemixRoleFromMSPRoleAll(t *testing.T) {
	t.Parallel()

	require.Equal(t, ADMIN.getValue(), GetIdemixRoleFromMSPRole(&m.MSPRole{Role: m.MSPRole_ADMIN}))
	require.Equal(t, CLIENT.getValue(), GetIdemixRoleFromMSPRole(&m.MSPRole{Role: m.MSPRole_CLIENT}))
	require.Equal(t, MEMBER.getValue(), GetIdemixRoleFromMSPRole(&m.MSPRole{Role: m.MSPRole_MEMBER}))
	require.Equal(t, PEER.getValue(), GetIdemixRoleFromMSPRole(&m.MSPRole{Role: m.MSPRole_PEER}))
	// default case
	require.Equal(t, MEMBER.getValue(), GetIdemixRoleFromMSPRole(&m.MSPRole{Role: 999}))
}
