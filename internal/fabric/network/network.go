/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ordering"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var logger = logging.MustGetLogger()

type NewChannelFunc = func(network driver.FabricNetworkService, cfg config.Network, name string, quiet bool) (driver.Channel, error)

type Network struct {
	name   string
	driver string

	configService      config.Network
	localMembership    driver.LocalMembership
	idProvider         driver.IdentityProvider
	processorManager   driver.ProcessorManager
	transactionManager driver.TransactionManager
	sigService         vdriver.SigService

	ConsensusType string
	Ordering      driver.Ordering

	Metrics *metrics.Metrics

	NewChannel NewChannelFunc
	channels   lazy.Provider[string, driver.Channel]
}

func NewNetwork(
	name string,
	config config.Network,
	idProvider driver.IdentityProvider,
	localMembership driver.LocalMembership,
	sigService vdriver.SigService,
	fabricMetrics *metrics.Metrics,
	newChannel NewChannelFunc,
) (*Network, error) {
	n := &Network{
		name:            name,
		driver:          config.DriverName(),
		configService:   config,
		localMembership: localMembership,
		idProvider:      idProvider,
		sigService:      sigService,
		Metrics:         fabricMetrics,
		NewChannel:      newChannel,
	}
	n.channels = lazy.NewProvider(n.openChannel)
	return n, nil
}

func (n *Network) Name() string {
	return n.name
}

func (n *Network) Driver() string {
	return n.driver
}

func (n *Network) Channel(name string) (driver.Channel, error) {
	if len(name) == 0 {
		name = n.ConfigService().DefaultChannel()
	}
	return n.channels.Get(name)
}

func (n *Network) openChannel(name string) (driver.Channel, error) {
	logger.Debugf("Channel [%s] not found, allocate resources", name)
	ch, err := n.NewChannel(n, n.configService, name, n.configService.IsChannelQuiet(name))
	if err != nil {
		return nil, errors.Wrap(err, "error allocating channel")
	}
	return ch, nil
}

// Close closes every channel this network has opened so far, and waits for a channel still being
// opened to close it too. The channels stay cached, so a later Channel returns the closed one. A
// channel factory opens only the channels that fabric.<network>.channels declares, so those are
// the ones to look at. Channels that were configured but never opened are not created. A failure
// to close one channel does not prevent closing the others; the failures are returned joined.
func (n *Network) Close() error {
	var errs []error
	for _, name := range n.ConfigService().ChannelIDs() {
		ch, ok := n.channels.Await(name)
		if !ok {
			continue
		}
		if err := ch.Close(); err != nil {
			errs = append(errs, errors.Wrapf(err, "failed closing channel [%s:%s]", n.name, name))
		}
	}
	return errors.Join(errs...)
}

func (n *Network) IdentityProvider() driver.IdentityProvider {
	return n.idProvider
}

func (n *Network) LocalMembership() driver.LocalMembership {
	return n.localMembership
}

func (n *Network) ProcessorManager() driver.ProcessorManager {
	return n.processorManager
}

func (n *Network) TransactionManager() driver.TransactionManager {
	return n.transactionManager
}

func (n *Network) OrderingService() driver.Ordering {
	return n.Ordering
}

func (n *Network) SignerService() vdriver.SigService {
	return n.sigService
}

func (n *Network) ConfigService() driver.ConfigService {
	return n.configService
}

func (n *Network) Init() error {
	n.processorManager = rwset.NewProcessorManager(n, nil)
	tm := transaction.NewManager()
	tm.AddTransactionFactory(
		driver.EndorserTransaction,
		transaction.NewEndorserTransactionFactory(n.Name(), n, n.sigService),
	)
	n.transactionManager = tm
	n.Ordering = ordering.NewService(
		func(channelID string) (driver.EndorserTransactionService, error) {
			ch, err := n.Channel(channelID)
			if err != nil {
				return nil, err
			}
			return ch.TransactionService(), nil
		},
		n.sigService,
		n.configService,
		n.Metrics,
		peerclient.NewClientProvider(n.configService, n.LocalMembership().DefaultSigningIdentity()),
	)
	return nil
}

// SetTransactionManager replaces the transaction manager installed by Init.
// Call it after Init; a later Init call overwrites it.
func (n *Network) SetTransactionManager(tm driver.TransactionManager) {
	n.transactionManager = tm
}
