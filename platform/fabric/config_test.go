/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
)

func TestConfigService(t *testing.T) {
	t.Parallel()

	mockConf := &fdrivermock.ConfigService{}
	mockConf.DriverNameReturns("mydriver")
	mockConf.DefaultChannelReturns("mychannel")

	// The ConfigService struct fields are unexported and we don't have a NewConfigService function.
	// Since we are in the fabric package, we can instantiate it directly.
	cs := &ConfigService{confService: mockConf}

	require.Equal(t, "mydriver", cs.DriverName())
	require.Equal(t, 1, mockConf.DriverNameCallCount())

	require.Equal(t, "mychannel", cs.DefaultChannel())
	require.Equal(t, 1, mockConf.DefaultChannelCallCount())
}
