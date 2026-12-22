/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"

	"github.com/Chaguar/common/api/committerpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/channel/config"
	fconfig "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/ordering"
	frwset "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	fstore "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/lazy"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type VaultConstructor = func(
	channelName string,
	configService fconfig.Network,
	vaultStore fstore.VaultStore,
) (fdriver.Vault, error)

type LedgerConstructor func(
	channelName string,
	nw fdriver.FabricNetworkService,
	chaincodeManager fdriver.ChaincodeManager,
) (fdriver.Ledger, error)

type RWSetLoaderConstructor func(
	channel string,
	nw fdriver.FabricNetworkService,
	envelopeService fdriver.EnvelopeService,
	transactionService fdriver.EndorserTransactionService,
	vault frwset.RWSetInspector,
) (fdriver.RWSetLoader, error)

type DeliveryConstructor func(
	nw fdriver.FabricNetworkService,
	cfg fconfig.Network,
	channel string,
	peerClients delivery.Services,
	ledger fdriver.Ledger,
	vault delivery.Vault,
	callback fdriver.BlockCallback,
) (network.DeliveryService, error)

// MembershipService is the membership service of a channel: its membership
// queries, and an update that installs a configuration only once the ordering
// service has accepted it.
type MembershipService interface {
	fdriver.ChannelMembership
	// UpdateWith validates env, passes its orderer configuration to configure, and
	// installs it only if configure succeeds.
	UpdateWith(env *cb.Envelope, cs fconfig.Network, configure func(consensusType string, orderers []*grpcconn.ConnectionConfig) error) error
}

// MembershipConstructor builds the membership service of a channel.
type MembershipConstructor func(channelName string) MembershipService

const armaConsensusType = "arma"

// finalityServiceAdapter adapts finality.Manager to implement driver.Finality.
// It gets the manager on first use and keeps it once that succeeds; a failed attempt is
// retried on the next use.
type finalityServiceAdapter struct {
	manager lazy.Holder[finality.Manager]
}

func (f *finalityServiceAdapter) get() (finality.Manager, error) { return f.manager.Get() }

// IsFinal implements driver.Finality: it registers a finality listener for txID
// and waits for its status. An Invalid status returns an error wrapping
// fdriver.ErrTransactionInvalid, unless the committer reported a duplicate txID,
// and an Unknown status, which the manager reports when no verdict arrives in
// time or it stops, one wrapping fdriver.ErrFinalityTimeout.
func (f *finalityServiceAdapter) IsFinal(ctx context.Context, txID string) error {
	manager, err := f.get()
	if err != nil {
		return err
	}

	// Create a channel to receive the finality notification
	done := make(chan struct {
		status fdriver.ValidationCode
		err    error
	}, 1)

	// Create a listener that will be called when the transaction reaches finality
	listener := &finalityListener{
		onStatusFunc: func(_ context.Context, txID string, status fdriver.ValidationCode, statusMessage string) {
			var err error
			switch status {
			case fdriver.Valid:
			case fdriver.Invalid:
				// The committer rejects a later copy of a committed transaction as a
				// duplicate and notifies it under the same txID, so a duplicate does not
				// tell that the transaction failed.
				if statusMessage == committerpb.Status_REJECTED_DUPLICATE_TX_ID.String() {
					err = errors.Errorf("transaction [%s] is invalid: %s", txID, statusMessage)
					break
				}
				err = errors.Wrapf(fdriver.ErrTransactionInvalid, "transaction [%s] is invalid: %s", txID, statusMessage)
			case fdriver.Unknown:
				// No verdict arrived in time, or the manager stopped.
				err = errors.Wrapf(fdriver.ErrFinalityTimeout, "no verdict for transaction [%s], last known status [%s]", txID, status.String())
			default:
				err = errors.Errorf("transaction [%s] has unexpected status %d: %s", txID, status, statusMessage)
			}

			select {
			case done <- struct {
				status fdriver.ValidationCode
				err    error
			}{status: status, err: err}:
			default:
				// Channel already has a value, ignore
			}
		},
	}

	// Register the listener
	if err := manager.AddFinalityListener(ctx, txID, listener); err != nil {
		return errors.Wrapf(err, "failed to add finality listener for transaction [%s]", txID)
	}

	// Ensure cleanup: remove the listener when we're done
	defer func() {
		if err := manager.RemoveFinalityListener(ctx, txID, listener); err != nil {
			logger.Warnf("failed to remove finality listener for transaction [%s]: %v", txID, err)
		}
	}()

	// Wait for either the finality notification or context cancellation
	select {
	case result := <-done:
		return result.err
	case <-ctx.Done():
		return errors.Wrapf(ctx.Err(), "context cancelled while waiting for transaction [%s] finality", txID)
	}
}

// finalityListener implements fdriver.FinalityListener.
type finalityListener struct {
	onStatusFunc func(ctx context.Context, txID string, status fdriver.ValidationCode, statusMessage string)
}

func (l *finalityListener) OnStatus(ctx context.Context, txID string, status fdriver.ValidationCode, statusMessage string) {
	l.onStatusFunc(ctx, txID, status, statusMessage)
}

type fakeVault struct{}

func (*fakeVault) GetLastTxID(_ context.Context) (string, error) {
	return "", nil
}

func (*fakeVault) GetLastBlock(context.Context) (uint64, error) {
	return 0, nil
}

// newChannelConfigMonitor creates the channel configuration monitor without starting it.
func newChannelConfigMonitor(nw fdriver.FabricNetworkService, cfg fconfig.Network, channel string, channelMembershipService MembershipService, qsProvider queryservice.Provider, ledger fdriver.Ledger) (*config.ChannelConfigMonitor, error) {
	qs, err := qsProvider.Get(nw.Name())
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get query service for network [%s]", nw.Name())
	}

	monitorConfig, err := config.NewConfig(cfg)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create channel config monitor config for channel [%s]", channel)
	}

	if ledger == nil {
		return nil, errors.Errorf("no ledger for channel [%s]", channel)
	}

	// Create adapters for the interfaces
	orderingServiceAdapter := &orderingServiceAdapter{os: nw.OrderingService()}

	// Create the monitor with the required dependencies
	monitor, err := config.NewChannelConfigMonitor(
		monitorConfig,
		qs,
		channelMembershipService,
		orderingServiceAdapter,
		&ledgerAdapter{ledger: ledger},
		cfg,
		nw.Name(),
		channel,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create channel config monitor for channel [%s]", channel)
	}

	return monitor, nil
}

// ledgerAdapter adapts fdriver.Ledger to config.Ledger. The monitor needs a
// block's metadata, which fdriver.Block does not expose; the Chaguar ledger's
// blocks carry the protobuf block and so expose its getters.
type ledgerAdapter struct {
	ledger fdriver.Ledger
}

func (a *ledgerAdapter) Height(ctx context.Context) (uint64, error) {
	info, err := a.ledger.GetLedgerInfo(ctx)
	if err != nil {
		return 0, err
	}
	return info.Height, nil
}

func (a *ledgerAdapter) GetBlockByNumber(ctx context.Context, number uint64) (*cb.Block, error) {
	b, err := a.ledger.GetBlockByNumber(ctx, number)
	if err != nil {
		return nil, err
	}
	pb, ok := b.(interface {
		GetHeader() *cb.BlockHeader
		GetData() *cb.BlockData
		GetMetadata() *cb.BlockMetadata
	})
	if !ok {
		return nil, errors.Errorf("block [%d] of type [%T] does not expose its protobuf content", number, b)
	}
	return &cb.Block{Header: pb.GetHeader(), Data: pb.GetData(), Metadata: pb.GetMetadata()}, nil
}

// orderingServiceAdapter adapts fdriver.Ordering to config.OrderingService
type orderingServiceAdapter struct {
	os fdriver.Ordering
}

func (a *orderingServiceAdapter) Configure(consensusType string, orderers []*grpcconn.ConnectionConfig) error {
	// Cast to *ordering.ChannelConfigMonitor which has the Configure method
	orderingService, ok := a.os.(*ordering.Service)
	if !ok {
		return errors.New("ordering service is not an *ordering.ChannelConfigMonitor")
	}
	// Translate "arma" to BFT for backward compatibility with the Chaguar orderer,
	// which uses "arma" as the consensus type in genesis blocks.
	if consensusType == armaConsensusType {
		consensusType = ordering.BFT
	}
	return orderingService.Configure(consensusType, orderers)
}

// committerService implements the driver.Committer interface to offer only the finality service
// and to start the channel configuration monitor. Its other methods are not implemented,
// because Chaguar does not need them.
type committerService struct {
	finalityService fdriver.Finality
	monitor         *config.ChannelConfigMonitor
}

func (s *committerService) IsFinal(ctx context.Context, txID string) error {
	if s.finalityService != nil {
		return s.finalityService.IsFinal(ctx, txID)
	}
	return nil
}

func (*committerService) ReloadConfigTransactions(context.Context) error {
	return nil
}

func (*committerService) Commit(_ context.Context, _ *cb.Block) error {
	return nil
}

// Start gets the finality listener manager and starts the channel configuration monitor,
// which runs until ctx is done or the channel closes. Start fails if the monitor already runs.
func (s *committerService) Start(ctx context.Context) error {
	if lm, ok := s.finalityService.(*finalityServiceAdapter); ok {
		if _, err := lm.get(); err != nil {
			return err
		}
	}
	if s.monitor == nil {
		return nil
	}
	if err := s.monitor.Start(ctx); err != nil {
		return errors.Wrap(err, "failed to start channel config monitor")
	}
	return nil
}

func (*committerService) ProcessNamespace(_ ...vstore.Namespace) error {
	return nil
}

func (s *committerService) AddFinalityListener(ctx context.Context, txID string, listener fdriver.FinalityListener) error {
	if s.finalityService != nil {
		if lm, ok := s.finalityService.(*finalityServiceAdapter); ok {
			manager, err := lm.get()
			if err != nil {
				return err
			}
			return manager.AddFinalityListener(ctx, txID, listener)
		}
	}
	return nil
}

func (s *committerService) RemoveFinalityListener(ctx context.Context, txID string, listener fdriver.FinalityListener) error {
	if s.finalityService != nil {
		if lm, ok := s.finalityService.(*finalityServiceAdapter); ok {
			manager, err := lm.get()
			if err != nil {
				return err
			}
			return manager.RemoveFinalityListener(ctx, txID, listener)
		}
	}
	return nil
}

type noopDeliveryService struct {
	network.DeliveryService
}

func (*noopDeliveryService) Start(_ context.Context) error {
	return nil
}
