/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config"
	finalityimpl "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/finality"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

var logger = logging.MustGetLogger()

type factory struct {
	envelopeKVS             storage.EnvelopeStore
	metadataKVS             storage.MetadataStore
	endorserTxKVS           storage.EndorseTxStore
	newVault                VaultConstructor
	channelConfigProvider   network.ChannelConfigProvider
	newLedger               LedgerConstructor
	newRWSetLoader          RWSetLoaderConstructor
	newDelivery             DeliveryConstructor
	newMembership           MembershipConstructor
	queryServiceProvider    queryservice.Provider
	finalityManagerProvider finality.ManagerProvider
}

func NewFactory(
	envelopeKVS storage.EnvelopeStore,
	metadataKVS storage.MetadataStore,
	endorserTxKVS storage.EndorseTxStore,
	newVault VaultConstructor,
	channelConfigProvider network.ChannelConfigProvider,
	newLedger LedgerConstructor,
	newRWSetLoader RWSetLoaderConstructor,
	newDelivery DeliveryConstructor,
	newMembership MembershipConstructor,
	queryServiceProvider queryservice.Provider,
	finalityManagerProvider finality.ManagerProvider,
) *factory {
	return &factory{
		envelopeKVS:             envelopeKVS,
		metadataKVS:             metadataKVS,
		endorserTxKVS:           endorserTxKVS,
		newVault:                newVault,
		channelConfigProvider:   channelConfigProvider,
		newLedger:               newLedger,
		newRWSetLoader:          newRWSetLoader,
		newDelivery:             newDelivery,
		newMembership:           newMembership,
		queryServiceProvider:    queryServiceProvider,
		finalityManagerProvider: finalityManagerProvider,
	}
}

// NewChannel builds the Chaguar channel channelName of nw. A channel that
// fabric.<network>.channels does not declare is an error, returned before any part of the
// channel is built. A Chaguar channel opens no store of its own: its vault reads through the
// query service. NewChannel starts nothing and opens no connection: the channel gets its
// finality listener manager and starts its channel configuration monitor when its committer
// starts, with the committer's Start context, and stops the monitor when the channel closes.
// IsFinal before then gets the listener manager on first use.
func (f *factory) NewChannel(_ context.Context, nw driver.FabricNetworkService, cfg fconfig.Network, channelName string, _ bool) (driver.Channel, error) {
	if _, err := f.channelConfigProvider.GetChannelConfig(nw.Name(), channelName); err != nil {
		return nil, errors.Wrapf(err, "failed getting channel config for [%s]", channelName)
	}

	vault, err := f.newVault(channelName, cfg, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating vault for channel [%s]", channelName)
	}
	envelopeService := transaction.NewEnvelopeService(f.envelopeKVS, nw.Name(), channelName)
	transactionService := transaction.NewEndorseTransactionService(f.endorserTxKVS, nw.Name(), channelName)
	metadataService := transaction.NewMetadataService(f.metadataKVS, nw.Name(), channelName)
	clientProvider := peerclient.NewClientProvider(cfg, nw.LocalMembership().DefaultSigningIdentity())

	channelMembershipService := f.newMembership(channelName)

	// Committers
	rwSetLoader, err := f.newRWSetLoader(channelName, nw, envelopeService, transactionService, vault)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating RWSetLoader for channel [%s]", channelName)
	}

	ledger, err := f.newLedger(channelName, nw, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating ledger for channel [%s]", channelName)
	}

	// Delivery
	deliveryService, err := f.newDelivery(nw, cfg, channelName, clientProvider, ledger, &fakeVault{}, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating delivery for channel [%s]", channelName)
	}

	finalityService := &finalityServiceAdapter{
		manager: lazy.NewHolder(func() (finality.Manager, error) {
			listenerManager, err := f.finalityManagerProvider.Manager(nw.Name())
			if err != nil {
				return nil, errors.Wrapf(err, "failed creating listener manager of network [%s] for channel [%s]", nw.Name(), channelName)
			}
			// The committer's notification stream reports each transaction once, so the manager
			// on its own cannot answer for one it has already reported. The vault resolves status
			// through the query service; see finality.ResolvingListenerManager and issue #1714.
			return finalityimpl.NewResolvingListenerManager(listenerManager, vault), nil
		}, nil),
	}

	monitor, err := newChannelConfigMonitor(nw, cfg, channelName, channelMembershipService, f.queryServiceProvider, ledger)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating channel config monitor for channel [%s]", channelName)
	}

	c := &network.Channel{
		ChannelName:              channelName,
		FinalityService:          finalityService,
		VaultService:             vault,
		ES:                       envelopeService,
		TS:                       transactionService,
		MS:                       metadataService,
		DeliveryService:          &noopDeliveryService{DeliveryService: deliveryService},
		RWSetLoaderService:       rwSetLoader,
		LedgerService:            ledger,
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
	driver.Channel
	Monitor *config.ChannelConfigMonitor
}

// Close closes the channel and stops its channel configuration monitor if it runs.
func (c *channel) Close() error {
	err := c.Channel.Close()
	if c.Monitor.IsRunning() {
		err = errors.Join(err, c.Monitor.Stop())
	}
	return err
}
