/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"context"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type Manager struct {
	NetworkID       string
	ChannelID       string
	ConfigService   config.Network
	ChannelConfig   driver.ChannelConfig
	NumRetries      uint
	RetrySleep      time.Duration
	LocalMembership driver.LocalMembership
	PeerClients     Services
	SignerService   vdriver.SigService
	Broadcaster     Broadcaster
	Finality        driver.Finality
	MSPProvider     MSPProvider

	chaincodes lazy.Provider[string, driver.Chaincode]

	// ctx bounds the lifetime of resources (e.g. per-chaincode discovery
	// caches) created by this Manager. cancel is invoked by Stop.
	ctx    context.Context
	cancel context.CancelFunc
}

func NewManager(
	ctx context.Context,
	networkID string,
	channelID string,
	configService config.Network,
	channelConfig driver.ChannelConfig,
	numRetries uint,
	retrySleep time.Duration,
	localMembership driver.LocalMembership,
	peerClients Services,
	signerService vdriver.SigService,
	broadcaster Broadcaster,
	finality driver.Finality,
	mspProvider MSPProvider,
) *Manager {
	mctx, cancel := context.WithCancel(ctx)
	m := &Manager{
		NetworkID:       networkID,
		ChannelID:       channelID,
		ConfigService:   configService,
		ChannelConfig:   channelConfig,
		NumRetries:      numRetries,
		RetrySleep:      retrySleep,
		LocalMembership: localMembership,
		PeerClients:     peerClients,
		SignerService:   signerService,
		Broadcaster:     broadcaster,
		Finality:        finality,
		MSPProvider:     mspProvider,
		ctx:             mctx,
		cancel:          cancel,
	}
	m.chaincodes = lazy.NewProvider(m.newChaincode)
	return m
}

// Stop cancels the Manager's context, stopping all per-chaincode discovery
// caches (and any other resource whose lifetime is bound to it).
func (m *Manager) Stop() {
	m.cancel()
}

// Chaincode returns a chaincode handler for the passed chaincode name
func (m *Manager) Chaincode(name string) driver.Chaincode {
	ch, _ := m.chaincodes.Get(name) // newChaincode never fails
	return ch
}

func (m *Manager) newChaincode(name string) (driver.Chaincode, error) {
	return NewChaincode(
		m.ctx,
		name,
		m.ConfigService,
		m.ChannelConfig,
		m.LocalMembership,
		m.PeerClients,
		m.SignerService,
		m.Broadcaster,
		m.Finality,
		m.MSPProvider,
	), nil
}
