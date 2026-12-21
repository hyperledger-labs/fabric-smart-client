/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"context"
	"io"
	"slices"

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

// NewChannelFunc opens the channel name of network under ctx: it opens the channel's stores and
// replays its configuration. On failure it releases what it opened.
type NewChannelFunc = func(ctx context.Context, network driver.FabricNetworkService, cfg config.Network, name string, quiet bool) (driver.Channel, error)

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
	channels   lazy.Provider[openRequest, driver.Channel]
}

// openRequest names the channel to open and the context to open it under; the channel cache is
// keyed by the name alone.
type openRequest struct {
	ctx  context.Context //nolint:containedctx // bounds one open, never kept
	name string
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
	n.channels = lazy.NewProviderWithKeyMapper(func(r openRequest) string { return r.name }, n.openChannel)
	return n, nil
}

func (n *Network) Name() string {
	return n.name
}

func (n *Network) Driver() string {
	return n.driver
}

// Open opens the channel name under ctx, unless it is open already. The node opens every configured channel when it starts; Channel, Ledger and
// Committer only look channels up. A failed open leaves the channel closed, so a later Open
// tries again.
func (n *Network) Open(ctx context.Context, name string) error {
	_, err := n.channels.Get(openRequest{ctx: ctx, name: name})
	return err
}

// Channel returns the open channel name, or the default channel when name is empty. A
// configured channel that is not open fails with "channel [name] is not open".
func (n *Network) Channel(name string) (driver.Channel, error) {
	if len(name) == 0 {
		name = n.ConfigService().DefaultChannel()
	}
	if ch, ok := n.channels.Peek(openRequest{name: name}); ok {
		return ch, nil
	}
	if slices.Contains(n.ConfigService().ChannelIDs(), name) {
		return nil, errors.Errorf("channel [%s] is not open", name)
	}
	return nil, errors.Errorf("channel [%s] is not configured on network [%s]", name, n.name)
}

func (n *Network) openChannel(r openRequest) (driver.Channel, error) {
	ch, err := n.NewChannel(r.ctx, n, n.configService, r.name, n.configService.IsChannelQuiet(r.name))
	if err != nil {
		return nil, errors.Wrapf(err, "failed opening channel [%s:%s]", n.name, r.name)
	}
	return ch, nil
}

// Close closes every channel this network has opened so far, and waits for a channel still being
// opened to close it too. The channels stay cached, so a later Channel returns the closed one. A
// channel factory opens only the channels that fabric.<network>.channels declares, so those are
// the ones to look at. Channels that were configured but never opened are not created. It then
// closes the local membership if that implements io.Closer, which stops its idemix identity
// provisioning. A failure to close one channel does not prevent closing the others or the local
// membership; the failures are returned joined.
func (n *Network) Close() error {
	var errs []error
	for _, name := range n.ConfigService().ChannelIDs() {
		ch, ok := n.channels.Await(openRequest{name: name})
		if !ok {
			continue
		}
		if err := ch.Close(); err != nil {
			errs = append(errs, errors.Wrapf(err, "failed closing channel [%s:%s]", n.name, name))
		}
	}
	if c, ok := n.localMembership.(io.Closer); ok {
		if err := c.Close(); err != nil {
			errs = append(errs, errors.Wrapf(err, "failed closing local membership of [%s]", n.name))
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
