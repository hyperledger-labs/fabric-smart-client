/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package libp2p is the libp2p P2P host of the view platform's comm layer, which a node uses when
// fsc.p2p.type is libp2p. NewHostFactory builds its hosts.
package libp2p

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/driver"
	vmetrics "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
)

// P2PCommunicationType is a string identifier for the libp2p implementation of the p2p comm stack.
const P2PCommunicationType = "libp2p"

type hostFactory struct {
	metrics *metrics
	config  libp2pConfig
}

// NewHostFactory returns the factory of libp2p hosts that cs configures: the listen address
// fsc.p2p.listenAddress, the key fsc.identity.key.file, and the fsc.p2p.opts.libp2p.* keys.
// It reads cs once, when called.
func NewHostFactory(cs driver.ConfigService, m vmetrics.Provider) commdriver.HostFactory {
	return &hostFactory{
		metrics: newMetrics(m),
		config:  newConfig(cs),
	}
}

// NewHost creates a host with the key at config.PrivateKeyPath.
func (f *hostFactory) NewHost(context.Context) (commdriver.P2PHost, error) {
	logger.Debugf("libp2p: Generating new host, privateKeyPath [%s]...", f.config.PrivateKeyPath())
	k, err := newCryptoPrivKeyFromMSP(f.config.PrivateKeyPath())
	if err != nil {
		return nil, err
	}
	return newLibP2PHost(f.config, k, f.metrics)
}
