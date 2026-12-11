/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"

	channelconfig "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/channel/config"
	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/finality"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/driver/config"
	genericservices "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/services"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/services/db/driver/multiplexed"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

var logger = logging.MustGetLogger()

type provider struct {
	configProvider          config.Provider
	envelopeKVS             fdriver.EnvelopeStore
	metadataKVS             fdriver.MetadataStore
	endorserTxKVS           fdriver.EndorseTxStore
	newVault                VaultConstructor
	drivers                 multiplexed.Driver
	channelConfigProvider   fdriver.ChannelConfigProvider
	newLedger               LedgerConstructor
	newRWSetLoader          RWSetLoaderConstructor
	newDelivery             DeliveryConstructor
	newMembership           MembershipConstructor
	useFilteredDelivery     bool
	queryServiceProvider    queryservice.Provider
	listenerManagerProvider finality.ListenerManagerProvider
}

func NewProvider(
	configProvider config.Provider,
	envelopeKVS fdriver.EnvelopeStore,
	metadataKVS fdriver.MetadataStore,
	endorserTxKVS fdriver.EndorseTxStore,
	drivers multiplexed.Driver,
	newVault VaultConstructor,
	channelConfigProvider fdriver.ChannelConfigProvider,
	newLedger LedgerConstructor,
	newRWSetLoader RWSetLoaderConstructor,
	newDelivery DeliveryConstructor,
	newMembership MembershipConstructor,
	useFilteredDelivery bool,
	queryServiceProvider queryservice.Provider,
	listenerManagerProvider finality.ListenerManagerProvider,
) *provider {
	return &provider{
		configProvider:          configProvider,
		envelopeKVS:             envelopeKVS,
		metadataKVS:             metadataKVS,
		endorserTxKVS:           endorserTxKVS,
		newVault:                newVault,
		drivers:                 drivers,
		channelConfigProvider:   channelConfigProvider,
		newLedger:               newLedger,
		newRWSetLoader:          newRWSetLoader,
		newDelivery:             newDelivery,
		newMembership:           newMembership,
		useFilteredDelivery:     useFilteredDelivery,
		queryServiceProvider:    queryServiceProvider,
		listenerManagerProvider: listenerManagerProvider,
	}
}

// NewChannel builds the Chaguar channel channelName of nw. A Chaguar channel opens no store of
// its own: its vault reads through the query service. NewChannel starts nothing and opens no
// connection: the channel gets its finality listener manager and starts its channel
// configuration monitor when its committer starts, with the committer's Start context, and
// stops the monitor when the channel closes. IsFinal before then gets the listener manager on
// first use.
func (p *provider) NewChannel(_ context.Context, nw fdriver.FabricNetworkService, channelName string, _ bool) (fdriver.Channel, error) {
	vault, err := p.newVault(channelName, nw.ConfigService(), nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating vault for channel [%s]", channelName)
	}
	envelopeService := transaction.NewEnvelopeService(p.envelopeKVS, nw.Name(), channelName)
	transactionService := transaction.NewEndorseTransactionService(p.endorserTxKVS, nw.Name(), channelName)
	metadataService := transaction.NewMetadataService(p.metadataKVS, nw.Name(), channelName)
	peerService := genericservices.NewClientFactory(nw.ConfigService(), nw.LocalMembership().DefaultSigningIdentity())

	channelMembershipService := p.newMembership(channelName)

	// Committers
	rwSetLoaderService, err := p.newRWSetLoader(channelName, nw, envelopeService, transactionService, vault)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating RWSetLoader for channel [%s]", channelName)
	}

	ledgerService, err := p.newLedger(channelName, nw, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating ledger for channel [%s]", channelName)
	}

	// Delivery
	deliveryService, err := p.newDelivery(nw, channelName, peerService, ledgerService, &fakeVault{}, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating delivery for channel [%s]", channelName)
	}

	finalityService := &finalityServiceAdapter{
		newManager: func() (finality.ListenerManager, error) {
			listenerManager, err := p.listenerManagerProvider.NewManager(nw.Name(), channelName)
			if err != nil {
				return nil, errors.Wrapf(err, "failed creating listener manager for channel [%s]", channelName)
			}
			// The committer's notification stream reports each transaction once, so the manager
			// on its own cannot answer for one it has already reported. The vault resolves status
			// through the query service; see finality.ResolvingListenerManager and issue #1714.
			return finalityimpl.NewResolvingListenerManager(listenerManager, vault), nil
		},
	}

	monitor, err := newChannelConfigMonitor(nw, channelName, channelMembershipService, p.queryServiceProvider)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating channel config monitor for channel [%s]", channelName)
	}

	c := &generic.Channel{
		ChannelName:              channelName,
		FinalityService:          finalityService,
		VaultService:             vault,
		ES:                       envelopeService,
		TS:                       transactionService,
		MS:                       metadataService,
		DeliveryService:          &noopDeliveryService{DeliveryService: deliveryService},
		RWSetLoaderService:       rwSetLoaderService,
		LedgerService:            ledgerService,
		ChannelMembershipService: channelMembershipService,
		ChaincodeManagerService:  nil,
		Platform:                 nw.ConfigService().DriverName(),
		CommitterService:         &committerService{finalityService: finalityService, monitor: monitor},
	}

	return &channel{
		Channel: c,
		Monitor: monitor,
	}, nil
}

type channel struct {
	fdriver.Channel
	Monitor *channelconfig.ChannelConfigMonitor
}

// Close closes the channel and stops its channel configuration monitor if it runs.
func (c *channel) Close() error {
	err := c.Channel.Close()
	if c.Monitor.IsRunning() {
		err = errors.Join(err, c.Monitor.Stop())
	}
	return err
}
