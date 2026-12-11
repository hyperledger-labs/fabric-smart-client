/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/identity/x509"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

func TestLoad(t *testing.T) {
	t.Parallel()
	cs, err := vconfig.NewService("./testdata")
	require.NoError(t, err)
	svc, err := config.NewService(cs, "default", true)
	require.NoError(t, err)
	msps, err := svc.MSPs()
	require.NoError(t, err)
	require.Len(t, msps, 3)
	require.Equal(t, "alice", msps[0].ID)

	b, err := x509.ToBCCSPOpts(msps[0].Opts[x509.BCCSPOptField])
	require.NoError(t, err)
	require.NotNil(t, b.SW)
	assert.Equal(t, "SHA2", b.SW.Hash)
	require.NotNil(t, b.PKCS11)
	assert.Equal(t, 256, b.PKCS11.Security)
	assert.Equal(t, "ForFSC", b.PKCS11.Label)
	assert.Equal(t, "98765432", b.PKCS11.Pin)

	// testchannel sets chaincodes and finality.forPartiesWaitTimeout, keys the configuration
	// does not define; loading ignores them.
	assert.Equal(t, []string{"testchannel"}, svc.ChannelIDs())
}
