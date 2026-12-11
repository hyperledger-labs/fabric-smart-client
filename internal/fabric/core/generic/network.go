/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package generic

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/ordering"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/services"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

var logger = logging.MustGetLogger()

// NewChannelFunc opens the channel name of network under ctx: it opens the channel's stores and
// replays its configuration. On failure it releases what it opened.
type NewChannelFunc = func(ctx context.Context, network driver.FabricNetworkService, name string, quiet bool) (driver.Channel, error)

type Network struct {
	name   string
	driver string

	configService      driver.ConfigService
	localMembership    driver.LocalMembership
	idProvider         driver.IdentityProvider
	processorManager   driver.ProcessorManager
	transactionManager driver.TransactionManager
	sigService         driver.SignerService

	ConsensusType string
	Ordering      driver.Ordering

	Metrics *metrics.Metrics

	NewChannel   NewChannelFunc
	ChannelMap   map[string]driver.Channel
	ChannelMutex sync.RWMutex
	// openMutex serializes Open, which builds a channel without holding ChannelMutex, so a
	// lookup never waits for a channel being opened.
	openMutex sync.Mutex
}

func NewNetwork(
	name string,
	config driver.ConfigService,
	idProvider driver.IdentityProvider,
	localMembership driver.LocalMembership,
	sigService driver.SignerService,
	metrics *metrics.Metrics,
	newChannel NewChannelFunc,
) (*Network, error) {
	return &Network{
		name:            name,
		driver:          config.DriverName(),
		configService:   config,
		ChannelMap:      map[string]driver.Channel{},
		localMembership: localMembership,
		idProvider:      idProvider,
		sigService:      sigService,
		Metrics:         metrics,
		NewChannel:      newChannel,
	}, nil
}

func (f *Network) Name() string {
	return f.name
}

func (f *Network) Driver() string {
	return f.driver
}

// Open opens the channel name, or the default channel when name is empty, under ctx, unless it
// is open already. The node opens every configured channel when it starts; Channel, Ledger and
// Committer only look channels up. A failed open leaves the channel closed, so a later Open
// tries again.
func (f *Network) Open(ctx context.Context, name string) error {
	if len(name) == 0 {
		name = f.ConfigService().DefaultChannel()
	}
	f.openMutex.Lock()
	defer f.openMutex.Unlock()
	f.ChannelMutex.RLock()
	_, ok := f.ChannelMap[name]
	f.ChannelMutex.RUnlock()
	if ok {
		return nil
	}
	ch, err := f.NewChannel(ctx, f, name, f.ConfigService().IsChannelQuiet(name))
	if err != nil {
		return errors.Wrapf(err, "failed opening channel [%s:%s]", f.name, name)
	}
	f.ChannelMutex.Lock()
	f.ChannelMap[name] = ch
	f.ChannelMutex.Unlock()
	return nil
}

// Channel returns the open channel name, or the default channel when name is empty. A
// configured channel that is not open fails with "channel [name] is not open".
func (f *Network) Channel(name string) (driver.Channel, error) {
	if len(name) == 0 {
		name = f.ConfigService().DefaultChannel()
	}
	f.ChannelMutex.RLock()
	ch, ok := f.ChannelMap[name]
	f.ChannelMutex.RUnlock()
	if ok {
		return ch, nil
	}
	if slices.Contains(f.ConfigService().ChannelIDs(), name) {
		return nil, errors.Errorf("channel [%s] is not open", name)
	}
	return nil, errors.Errorf("channel [%s] is not configured on network [%s]", name, f.name)
}

// Close closes every channel this network has opened. A failure to close one channel does not prevent closing
// the others; the failures are returned joined.
func (f *Network) Close() error {
	f.ChannelMutex.RLock()
	channels := maps.Clone(f.ChannelMap)
	f.ChannelMutex.RUnlock()

	var errs []error
	for name, ch := range channels {
		if err := ch.Close(); err != nil {
			errs = append(errs, errors.Wrapf(err, "failed closing channel [%s:%s]", f.name, name))
		}
	}
	return errors.Join(errs...)
}

func (f *Network) Ledger(name string) (driver.Ledger, error) {
	ch, err := f.Channel(name)
	if err != nil {
		return nil, err
	}
	return ch.Ledger(), nil
}

func (f *Network) Committer(name string) (driver.Committer, error) {
	ch, err := f.Channel(name)
	if err != nil {
		return nil, err
	}
	return ch.Committer(), nil
}

func (f *Network) IdentityProvider() driver.IdentityProvider {
	return f.idProvider
}

func (f *Network) LocalMembership() driver.LocalMembership {
	return f.localMembership
}

func (f *Network) ProcessorManager() driver.ProcessorManager {
	return f.processorManager
}

func (f *Network) TransactionManager() driver.TransactionManager {
	return f.transactionManager
}

func (f *Network) OrderingService() driver.Ordering {
	return f.Ordering
}

func (f *Network) SignerService() driver.SignerService {
	return f.sigService
}

func (f *Network) ConfigService() driver.ConfigService {
	return f.configService
}

func (f *Network) Init() error {
	f.processorManager = rwset.NewProcessorManager(f, nil)
	f.transactionManager = transaction.NewManager()
	f.transactionManager.AddTransactionFactory(
		driver.EndorserTransaction,
		transaction.NewEndorserTransactionFactory(f.Name(), f, f.sigService),
	)
	f.Ordering = ordering.NewService(
		func(channelID string) (driver.EndorserTransactionService, error) {
			ch, err := f.Channel(channelID)
			if err != nil {
				return nil, err
			}
			return ch.TransactionService(), nil
		},
		f.sigService,
		f.configService,
		f.Metrics,
		services.NewClientFactory(f.configService, f.LocalMembership().DefaultSigningIdentity()),
	)
	return nil
}

// SetTransactionManager replaces the transaction manager installed by Init.
// Call it after Init; a later Init call overwrites it.
func (f *Network) SetTransactionManager(tm driver.TransactionManager) {
	f.transactionManager = tm
}

type OrdererClientFactory struct {
	*services.ClientFactory
}

func (o *OrdererClientFactory) NewOrdererClient(cc grpcconn.ConnectionConfig) (services.OrdererClient, error) {
	return o.ClientFactory.NewOrdererClient(cc)
}
