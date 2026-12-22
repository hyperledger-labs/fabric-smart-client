/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package config_test

import (
	"testing"
	"time"

	"github.com/Chaguar/common/common/channelconfig"
	"github.com/Chaguar/common/core/config/configtest"
	"github.com/Chaguar/common/msp"
	cprotoutil "github.com/Chaguar/common/protoutil"
	"github.com/Chaguar/common/tools/configtxgen"
	"github.com/Chaguar/common/tools/configtxlator/update"
	"github.com/hyperledger/fabric-lib-go/bccsp/factory"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	ob "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	channelconfigmonitor "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/membership"
	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
)

// nextConfig returns the config transaction that follows current on channel: an
// update of the orderer batch timeout to timeout, signed by the SampleOrg admin.
func nextConfig(t *testing.T, channel string, current *cb.Config, admin msp.SigningIdentity, timeout string) (*cb.Envelope, *cb.Config) {
	t.Helper()
	bundle, err := channelconfig.NewBundle(channel, current, factory.GetDefault())
	require.NoError(t, err)

	updated := proto.Clone(current).(*cb.Config)
	updated.ChannelGroup.Groups["Orderer"].Values["BatchTimeout"].Value = cprotoutil.MarshalOrPanic(&ob.BatchTimeout{Timeout: timeout})
	configUpdate, err := update.Compute(current, updated)
	require.NoError(t, err)
	configUpdate.ChannelId = channel

	sigHeader, err := cprotoutil.NewSignatureHeader(admin)
	require.NoError(t, err)
	cue := &cb.ConfigUpdateEnvelope{ConfigUpdate: cprotoutil.MarshalOrPanic(configUpdate)}
	sh := cprotoutil.MarshalOrPanic(sigHeader)
	sig, err := admin.Sign(append(append([]byte(nil), sh...), cue.ConfigUpdate...))
	require.NoError(t, err)
	cue.Signatures = []*cb.ConfigSignature{{SignatureHeader: sh, Signature: sig}}

	updateEnv, err := cprotoutil.CreateSignedEnvelope(cb.HeaderType_CONFIG_UPDATE, channel, admin, cue, 0, 0)
	require.NoError(t, err)
	cenv, err := bundle.ConfigtxValidator().ProposeConfigUpdate(updateEnv)
	require.NoError(t, err)
	env, err := cprotoutil.CreateSignedEnvelope(cb.HeaderType_CONFIG, channel, admin, cenv, 0, 0)
	require.NoError(t, err)
	return env, cenv.Config
}

// TestMonitorCatchesUpThroughMembershipValidation runs the catch-up against the
// real membership service: the configs read from the ledger pass the Chaguar
// config validator one after the other.
func TestMonitorCatchesUpThroughMembershipValidation(t *testing.T) {
	t.Parallel()
	const channel = "testchannel"
	conf := configtxgen.Load(configtxgen.SampleAppChannelEtcdRaftProfile, configtest.GetDevConfigDir())
	genesisBlock := configtxgen.New(conf).GenesisBlockForChannel(channel)
	genesis := cprotoutil.ExtractEnvelopeOrPanic(genesisBlock, 0)
	payload, err := cprotoutil.UnmarshalPayload(genesis.Payload)
	require.NoError(t, err)
	genesisConfig, err := cprotoutil.UnmarshalConfigEnvelope(payload.Data)
	require.NoError(t, err)

	local, err := msp.LoadLocalMspDir(msp.DirLoadParameters{MspDir: configtest.GetDevMspDir(), MspName: "SampleOrg"})
	require.NoError(t, err)
	admin, err := local.GetDefaultSigningIdentity()
	require.NoError(t, err)

	first, config1 := nextConfig(t, channel, genesisConfig.Config, admin, "3s")
	second, _ := nextConfig(t, channel, config1, admin, "4s")

	ledger := ledgerOf(block(0, genesis), block(1, first), block(2, second))
	queryService := &mock.QueryService{}
	queryService.GetConfigTransactionReturnsOnCall(0, &queryservice.ConfigTransactionInfo{Envelope: genesis, Version: 0}, nil)
	queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{Envelope: second, Version: 2}, nil)

	members := membership.NewService(channel)
	monitor, err := channelconfigmonitor.NewChannelConfigMonitor(
		&channelconfigmonitor.Config{PollInterval: 10 * time.Millisecond, InitialRetryDelay: time.Millisecond, MaxRetryDelay: time.Millisecond},
		queryService, members, &mock.OrderingService{}, ledger, &fdrivermock.ConfigService{}, "testnet", channel,
	)
	require.NoError(t, err)
	require.NoError(t, monitor.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, monitor.Stop()) })

	require.Eventually(t, func() bool {
		seq, err := members.ConfigSequence()
		return err == nil && seq == 2
	}, 2*time.Second, 10*time.Millisecond, "the node never reaches config sequence 2")
}

// An update the ordering service refuses is not installed in the membership
// service either, and a later poll applies it again, now to both.
func TestMonitorRetriesAnUpdateTheOrderingServiceRefuses(t *testing.T) {
	t.Parallel()
	const channel = "testchannel"
	conf := configtxgen.Load(configtxgen.SampleAppChannelEtcdRaftProfile, configtest.GetDevConfigDir())
	genesisBlock := configtxgen.New(conf).GenesisBlockForChannel(channel)
	genesis := cprotoutil.ExtractEnvelopeOrPanic(genesisBlock, 0)
	payload, err := cprotoutil.UnmarshalPayload(genesis.Payload)
	require.NoError(t, err)
	genesisConfig, err := cprotoutil.UnmarshalConfigEnvelope(payload.Data)
	require.NoError(t, err)

	local, err := msp.LoadLocalMspDir(msp.DirLoadParameters{MspDir: configtest.GetDevMspDir(), MspName: "SampleOrg"})
	require.NoError(t, err)
	admin, err := local.GetDefaultSigningIdentity()
	require.NoError(t, err)
	first, _ := nextConfig(t, channel, genesisConfig.Config, admin, "3s")

	queryService := &mock.QueryService{}
	queryService.GetConfigTransactionReturnsOnCall(0, &queryservice.ConfigTransactionInfo{Envelope: genesis, Version: 0}, nil)
	queryService.GetConfigTransactionReturns(&queryservice.ConfigTransactionInfo{Envelope: first, Version: 1}, nil)
	ordering := &mock.OrderingService{}
	// the genesis config is accepted, its successor refused once
	ordering.ConfigureReturnsOnCall(1, errors.New("no broadcaster"))

	members := membership.NewService(channel)
	monitor, err := channelconfigmonitor.NewChannelConfigMonitor(
		&channelconfigmonitor.Config{PollInterval: 10 * time.Millisecond, InitialRetryDelay: time.Millisecond, MaxRetryDelay: time.Millisecond},
		queryService, members, ordering, ledgerOf(block(0, genesis), block(1, first)), &fdrivermock.ConfigService{}, "testnet", channel,
	)
	require.NoError(t, err)
	require.NoError(t, monitor.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, monitor.Stop()) })

	require.Eventually(t, func() bool {
		seq, err := members.ConfigSequence()
		return err == nil && seq == 1 && ordering.ConfigureCallCount() >= 3
	}, 2*time.Second, 10*time.Millisecond, "the refused update is never applied to both services")
}
