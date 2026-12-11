/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package channel

import (
	"context"
	"sync"

	"github.com/Chaguar/common/api/committerpb"
	"github.com/hyperledger/fabric-protos-go-apiv2/common"

	channelconfig "github.com/hyperledger-labs/fabric-smart-client/internal/chaguar/core/channel/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/ordering"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/finality"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/services/queryservice"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

type VaultConstructor = func(
	channelName string,
	configService fdriver.ConfigService,
	vaultStore fdriver.VaultStore,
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
	vault fdriver.RWSetInspector,
) (fdriver.RWSetLoader, error)

type DeliveryConstructor func(
	nw fdriver.FabricNetworkService,
	channel string,
	peerManager delivery.Services,
	ledger fdriver.Ledger,
	vault delivery.Vault,
	callback fdriver.BlockCallback,
) (generic.DeliveryService, error)

type MembershipConstructor func(channelName string) fdriver.MembershipService

const armaConsensusType = "arma"

// finalityServiceAdapter adapts finality.ListenerManager to implement driver.Finality.
// It gets the manager from newManager on first use and keeps it once newManager succeeds;
// a failed attempt is retried on the next use.
type finalityServiceAdapter struct {
	newManager func() (finality.ListenerManager, error)

	mu      sync.Mutex
	manager finality.ListenerManager
}

func (f *finalityServiceAdapter) get() (finality.ListenerManager, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.manager != nil {
		return f.manager, nil
	}
	m, err := f.newManager()
	if err != nil {
		return nil, err
	}
	f.manager = m
	return m, nil
}

// IsFinal implements driver.Finality: it registers a finality listener for txID
// and waits for its status. An Invalid status returns an error wrapping
// fdriver.ErrTransactionInvalid, unless the committer reported a duplicate txID.
func (f *finalityServiceAdapter) IsFinal(ctx context.Context, txID string) error {
	manager, err := f.get()
	if err != nil {
		return err
	}

	// Create a channel to receive the finality notification
	done := make(chan struct {
		status int
		err    error
	}, 1)

	// Create a listener that will be called when the transaction reaches finality
	listener := &finalityListener{
		onStatusFunc: func(_ context.Context, txID string, status int, statusMessage string) {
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
				err = errors.Errorf("transaction [%s] status is unknown: %s", txID, statusMessage)
			default:
				err = errors.Errorf("transaction [%s] has unexpected status %d: %s", txID, status, statusMessage)
			}

			select {
			case done <- struct {
				status int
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

// finalityListener implements the fabric.FinalityListener interface
type finalityListener struct {
	onStatusFunc func(ctx context.Context, txID string, status int, statusMessage string)
}

func (l *finalityListener) OnStatus(ctx context.Context, txID string, status int, statusMessage string) {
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
func newChannelConfigMonitor(nw fdriver.FabricNetworkService, channel string, channelMembershipService fdriver.MembershipService, qsProvider queryservice.Provider) (*channelconfig.ChannelConfigMonitor, error) {
	// Get query service for this channel
	qs, err := qsProvider.Get(nw.Name(), channel)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get query service for channel [%s]", channel)
	}

	monitorConfig, err := channelconfig.NewConfig(nw.ConfigService())
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create channel config monitor config for channel [%s]", channel)
	}

	// Create adapters for the interfaces
	orderingServiceAdapter := &orderingServiceAdapter{os: nw.OrderingService()}

	// Create the monitor with the required dependencies
	monitor, err := channelconfig.NewChannelConfigMonitor(
		monitorConfig,
		qs,
		channelMembershipService,
		orderingServiceAdapter,
		nw.ConfigService(),
		nw.Name(),
		channel,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to create channel config monitor for channel [%s]", channel)
	}

	return monitor, nil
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
	// Translate "arma" to BFT for backward compatibility with fabric-x-orderer,
	// which uses "arma" as the consensus type in genesis blocks.
	if consensusType == armaConsensusType {
		consensusType = ordering.BFT
	}
	return orderingService.Configure(consensusType, orderers)
}

// committerService implements the driver.Committer interface to offer only the finality service
// and to start the channel configuration monitor.
// The rest is not implemented because not needed by fabric-x
type committerService struct {
	finalityService fdriver.Finality
	monitor         *channelconfig.ChannelConfigMonitor
}

func (n *committerService) IsFinal(ctx context.Context, txID string) error {
	if n.finalityService != nil {
		return n.finalityService.IsFinal(ctx, txID)
	}
	return nil
}

func (*committerService) ReloadConfigTransactions(context.Context) error {
	return nil
}

func (*committerService) Commit(_ context.Context, _ *common.Block) error {
	return nil
}

// Start gets the finality listener manager and starts the channel configuration monitor,
// which runs until ctx is done or the channel closes. Start fails if the monitor already runs.
func (n *committerService) Start(ctx context.Context) error {
	if lm, ok := n.finalityService.(*finalityServiceAdapter); ok {
		if _, err := lm.get(); err != nil {
			return err
		}
	}
	if n.monitor == nil {
		return nil
	}
	if err := n.monitor.Start(ctx); err != nil {
		return errors.Wrap(err, "failed to start channel config monitor")
	}
	return nil
}

func (*committerService) ProcessNamespace(_ ...fdriver.Namespace) error {
	return nil
}

func (*committerService) AddTransactionFilter(_ fdriver.TransactionFilter) error {
	return nil
}

func (*committerService) Status(_ context.Context, _ fdriver.TxID) (fdriver.ValidationCode, string, error) {
	return 0, "", nil
}

func (n *committerService) AddFinalityListener(ctx context.Context, txID string, listener fdriver.FinalityListener) error {
	if n.finalityService != nil {
		if lm, ok := n.finalityService.(*finalityServiceAdapter); ok {
			manager, err := lm.get()
			if err != nil {
				return err
			}
			return manager.AddFinalityListener(ctx, txID, listener)
		}
	}
	return nil
}

func (n *committerService) RemoveFinalityListener(ctx context.Context, txID string, listener fdriver.FinalityListener) error {
	if n.finalityService != nil {
		if lm, ok := n.finalityService.(*finalityServiceAdapter); ok {
			manager, err := lm.get()
			if err != nil {
				return err
			}
			return manager.RemoveFinalityListener(ctx, txID, listener)
		}
	}
	return nil
}

func (*committerService) DiscardTx(_ context.Context, _ fdriver.TxID, _ string) error {
	return nil
}

func (*committerService) CommitTX(_ context.Context, _ fdriver.TxID, _ fdriver.BlockNum, _ fdriver.TxNum, _ *common.Envelope) error {
	return nil
}

type noopDeliveryService struct {
	generic.DeliveryService
}

func (*noopDeliveryService) Start(_ context.Context) error {
	return nil
}
