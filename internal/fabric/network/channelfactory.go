/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/multiplexed"
	fvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type VaultConstructor = func(
	channelName string,
	configService config.Network,
	vaultStore fstore.VaultStore,
) (*vault.Vault, error)

type LedgerConstructor func(
	channelName string,
	nw driver.FabricNetworkService,
	cfg config.Network,
	chaincodeManager driver.ChaincodeManager,
) (driver.Ledger, error)

type RWSetLoaderConstructor func(
	channel string,
	nw driver.FabricNetworkService,
	envelopeService driver.EnvelopeService,
	transactionService driver.EndorserTransactionService,
	vault rwset.RWSetInspector,
) (driver.RWSetLoader, error)

type CommitterConstructor func(
	nw driver.FabricNetworkService,
	cfg config.Network,
	channel string,
	vault committer.Vault,
	envelopeService driver.EnvelopeService,
	ledger driver.Ledger,
	rwSetLoader driver.RWSetLoader,
	channelMembershipService membership.MembershipService,
	fabricFinality committer.FabricFinality,
	quiet bool,
) (CommitterService, error)

type DeliveryConstructor func(
	nw driver.FabricNetworkService,
	cfg config.Network,
	channel string,
	peerClients delivery.Services,
	ledger driver.Ledger,
	vault delivery.Vault,
	callback driver.BlockCallback,
) (DeliveryService, error)

// MembershipConstructor builds the membership service for a channel.
//
// It returns the concrete *membership.Service rather than
// [membership.MembershipService] because this provider needs more than that
// interface offers: discovery validates the peers it is told about against the
// channel configuration, which takes both the channel's MSPs and its
// organizations' TLS root certificates from the same service, and needs a view
// of it that waits for the first configuration to arrive. Stating that here
// keeps a service that cannot supply it a compile error rather than a channel
// that fails to start.
type MembershipConstructor func(channelName string) *membership.Service

type ChannelFactory interface {
	NewChannel(ctx context.Context, nw driver.FabricNetworkService, cfg config.Network, name string, quiet bool) (driver.Channel, error)
}

type channelFactory struct {
	configProvider        fns.Provider
	envelopeKVS           storage.EnvelopeStore
	metadataKVS           storage.MetadataStore
	endorserTxKVS         storage.EndorseTxStore
	newVault              VaultConstructor
	drivers               multiplexed.Driver
	channelConfigProvider ChannelConfigProvider
	newLedger             LedgerConstructor
	newRWSetLoader        RWSetLoaderConstructor
	newCommitter          CommitterConstructor
	newDelivery           DeliveryConstructor
	newMembership         MembershipConstructor
	useFilteredDelivery   bool
}

func NewChannelFactory(
	configProvider fns.Provider,
	envelopeKVS storage.EnvelopeStore,
	metadataKVS storage.MetadataStore,
	endorserTxKVS storage.EndorseTxStore,
	drivers multiplexed.Driver,
	newVault VaultConstructor,
	channelConfigProvider ChannelConfigProvider,
	newLedger LedgerConstructor,
	newRWSetLoader RWSetLoaderConstructor,
	newCommitter CommitterConstructor,
	newDelivery DeliveryConstructor,
	newMembership MembershipConstructor,
	useFilteredDelivery bool,
) *channelFactory {
	return &channelFactory{
		configProvider:        configProvider,
		envelopeKVS:           envelopeKVS,
		metadataKVS:           metadataKVS,
		endorserTxKVS:         endorserTxKVS,
		newVault:              newVault,
		drivers:               drivers,
		channelConfigProvider: channelConfigProvider,
		newLedger:             newLedger,
		newRWSetLoader:        newRWSetLoader,
		newCommitter:          newCommitter,
		newDelivery:           newDelivery,
		newMembership:         newMembership,
		useFilteredDelivery:   useFilteredDelivery,
	}
}

// NewChannel opens the channel channelName of nw under ctx: it opens the vault store, which
// creates or migrates its schema, and replays the configuration transactions. On failure it
// closes the vault store.
func (f *channelFactory) NewChannel(ctx context.Context, nw driver.FabricNetworkService, cfg config.Network, channelName string, quiet bool) (_ driver.Channel, err error) {
	// Channel configuration
	channelConfig, err := f.channelConfigProvider.GetChannelConfig(nw.Name(), channelName)
	if err != nil {
		return nil, errors.Wrapf(err, "failed getting channel config for [%s]", channelName)
	}

	vaultStore, err := fvault.NewStore(ctx, nw.ConfigService().VaultPersistenceName(), f.drivers, nw.Name(), channelName)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating vault store for channel [%s]", channelName)
	}
	defer func() {
		if err != nil {
			if closeErr := vaultStore.Close(); closeErr != nil {
				logger.Warnf("failed closing vault store of channel [%s:%s]: %s", nw.Name(), channelName, closeErr)
			}
		}
	}()

	channelVault, err := f.newVault(channelName, cfg, vaultStore)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating vault for channel [%s]", channelName)
	}
	envelopeService := transaction.NewEnvelopeService(f.envelopeKVS, nw.Name(), channelName)
	transactionService := transaction.NewEndorseTransactionService(f.endorserTxKVS, nw.Name(), channelName)
	metadataService := transaction.NewMetadataService(f.metadataKVS, nw.Name(), channelName)
	clientProvider := peerclient.NewClientProvider(cfg, nw.LocalMembership().DefaultSigningIdentity())

	// Fabric finality
	fabricFinality, err := newDeliveryFinality(
		logger,
		channelName,
		cfg,
		clientProvider,
		nw.LocalMembership().DefaultSigningIdentity(),
		channelConfig.FinalityWaitTimeout(),
		f.useFilteredDelivery,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating fabric finality for channel [%s]", channelName)
	}

	channelMembershipService := f.newMembership(channelName)

	// Committers
	rwSetLoader, err := f.newRWSetLoader(
		channelName,
		nw,
		envelopeService,
		transactionService,
		channelVault,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "failed creating RWSetLoader for channel [%s]", channelName)
	}

	// The channel outlives ctx, which bounds only the open: its lifetime keeps ctx's values
	// but not its cancellation, and ends in Close.
	channelCtx, channelCancel := context.WithCancel(context.WithoutCancel(ctx))

	chaincodeManager := chaincode.NewManager(
		channelCtx,
		nw.Name(),
		channelName,
		cfg,
		channelConfig,
		channelConfig.GetNumRetries(),
		channelConfig.GetRetrySleep(),
		nw.LocalMembership(),
		clientProvider,
		nw.SignerService(),
		nw.OrderingService(),
		nil,
		channelMembershipService,
	)

	ledger, err := f.newLedger(
		channelName,
		nw,
		cfg,
		chaincodeManager,
	)
	if err != nil {
		channelCancel()
		return nil, errors.Wrapf(err, "failed creating ledger for channel [%s]", channelName)
	}

	committerService, err := f.newCommitter(
		nw,
		cfg,
		channelName,
		channelVault,
		envelopeService,
		ledger,
		rwSetLoader,
		channelMembershipService,
		fabricFinality,
		quiet,
	)
	if err != nil {
		channelCancel()
		return nil, errors.Wrapf(err, "failed creating committer for channel [%s]", channelName)
	}

	// Finality
	finalityService := committerService
	chaincodeManager.Finality = finalityService

	// Delivery
	deliveryService, err := f.newDelivery(
		nw,
		cfg,
		channelName,
		clientProvider,
		ledger,
		&vaultDeliveryWrapper{vaultStore: vaultStore},
		func(ctx context.Context, block *cb.Block) (bool, error) {
			return false, committerService.Commit(ctx, block)
		},
	)
	if err != nil {
		channelCancel()
		return nil, errors.Wrapf(err, "failed creating delivery for channel [%s]", channelName)
	}

	c := &Channel{
		ChannelName:              channelName,
		FinalityService:          finalityService,
		VaultService:             channelVault,
		ES:                       envelopeService,
		TS:                       transactionService,
		MS:                       metadataService,
		DeliveryService:          deliveryService,
		RWSetLoaderService:       rwSetLoader,
		LedgerService:            ledger,
		ChannelMembershipService: channelMembershipService,
		ChaincodeManagerService:  chaincodeManager,
		Platform:                 nw.ConfigService().DriverName(),
		CommitterService:         committerService,
		cancel:                   channelCancel,
	}
	if err := c.Init(ctx); err != nil {
		channelCancel()
		return nil, errors.Wrapf(err, "failed initializing Channel [%s]", channelName)
	}
	logger.Infof("channel [%s:%s] opened", nw.Name(), channelName)
	return c, nil
}

type vaultDeliveryWrapper struct {
	vaultStore fstore.VaultStore
}

func (w *vaultDeliveryWrapper) GetLastTxID(ctx context.Context) (string, error) {
	tx, err := w.vaultStore.GetLast(ctx)
	if err != nil {
		return "", err
	}

	if tx == nil {
		return "", nil
	}

	return tx.TxID, nil
}

func (*vaultDeliveryWrapper) GetLastBlock(context.Context) (uint64, error) {
	return 0, driver.ErrNotImplemented
}
