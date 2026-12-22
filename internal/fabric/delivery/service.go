/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package delivery

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics/connstate"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

// validationCodeAt safely returns the validation code for the transaction at
// index i in block. block.Data.Data and the TRANSACTIONS_FILTER metadata
// entry are populated independently by whoever produced the block, so a
// malformed or malicious block (delivered over the peer Deliver gRPC stream)
// can have a TRANSACTIONS_FILTER entry that is missing or shorter than
// Data.Data, which would otherwise panic on a bare slice index.
func validationCodeAt(block *cb.Block, i int) (uint8, error) {
	if block.Metadata == nil || len(block.Metadata.Metadata) <= int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		return 0, errors.Errorf("block [%d] metadata lacks transaction filter", block.GetHeader().GetNumber())
	}
	flags := driver.ValidationFlags(block.Metadata.Metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER])
	if i < 0 || i >= len(flags) {
		return 0, errors.Errorf("transaction index [%d] out of range for validation flags of length [%d] in block [%d]", i, len(flags), block.GetHeader().GetNumber())
	}
	return flags[i], nil
}

// Service is the channel-scoped entry point to the peer's Deliver service. It
// owns a long-running Delivery, started by Start, that feeds the committer, and
// it also serves one-off historical scans (ScanBlock, Scan and friends), each of
// which runs on its own short-lived Delivery.
type Service struct {
	channel             string
	channelConfig       driver.ChannelConfig
	NetworkName         string
	LocalMembership     driver.LocalMembership
	ConfigService       config.Network
	PeerClients         Services
	Ledger              driver.Ledger
	transactionManager  driver.TransactionManager
	acceptedHeaderTypes sets.Set[cb.HeaderType]
	isValid             func(code uint8) bool
	tracerProvider      tracing.Provider
	deliveryService     *Delivery
}

// NewService creates the delivery Service for a channel. It fails if
// channelConfig is nil, which would otherwise panic here: the buffer size is
// read off channelConfig while building the arguments to New. It also fails if
// isValid is nil.
//
// connMetrics receives the connection state of the long-running Delivery only;
// nil reports nothing. Scans do not report: they share the long-running
// stream's network, channel and peer labels, so a scan ending would mark that
// stream disconnected.
//
// isValid tells from an entry of a block's validation flags whether its
// transaction is valid. Scans use it for the IsValid of each transaction they
// deliver and to decide which invalid transactions to skip; on Fabric it is
// committer.IsFabricValid.
func NewService(
	channel string,
	channelConfig driver.ChannelConfig,
	networkName string,
	localMembership driver.LocalMembership,
	configService config.Network,
	peerClients Services,
	ledger driver.Ledger,
	vault Vault,
	transactionManager driver.TransactionManager,
	callback driver.BlockCallback,
	tracerProvider tracing.Provider,
	connMetrics *connstate.Metrics,
	acceptedHeaderTypes []cb.HeaderType,
	isValid func(code uint8) bool,
) (*Service, error) {
	if channelConfig == nil {
		return nil, errors.New("expected channelConfig, got nil")
	}
	if isValid == nil {
		return nil, errors.New("expected isValid, got nil")
	}

	deliveryService, err := New(
		networkName,
		channelConfig,
		localMembership,
		configService,
		peerClients,
		ledger,
		callback,
		vault,
		channelConfig.DeliveryBufferSize(),
		tracerProvider,
		connMetrics,
	)
	if err != nil {
		return nil, err
	}

	return &Service{
		channel:             channel,
		channelConfig:       channelConfig,
		NetworkName:         networkName,
		LocalMembership:     localMembership,
		ConfigService:       configService,
		PeerClients:         peerClients,
		Ledger:              ledger,
		deliveryService:     deliveryService,
		transactionManager:  transactionManager,
		tracerProvider:      tracerProvider,
		acceptedHeaderTypes: sets.New(acceptedHeaderTypes...),
		isValid:             isValid,
	}, nil
}

// Start begins streaming blocks in the background. It returns as soon as the
// delivery goroutine is running, and never returns an error.
func (s *Service) Start(ctx context.Context) error {
	s.deliveryService.Start(ctx)
	return nil
}

// Stop shuts the background delivery down cleanly. It is idempotent and does
// not affect scans already in flight, which own their own Delivery.
func (s *Service) Stop() {
	s.deliveryService.Stop(nil)
}

// runBlockScan runs a throwaway Delivery over this channel, starting from the
// position implied by vault, and invokes callback for each block. It blocks
// until the callback asks to stop, the callback fails, or ctx is cancelled.
func (s *Service) runBlockScan(ctx context.Context, vault Vault, callback driver.BlockCallback) error {
	deliveryService, err := New(
		s.NetworkName,
		s.channelConfig,
		s.LocalMembership,
		s.ConfigService,
		s.PeerClients,
		s.Ledger,
		callback,
		vault,
		s.channelConfig.DeliveryBufferSize(),
		s.tracerProvider,
		nil,
	)
	if err != nil {
		return err
	}

	return deliveryService.Run(ctx)
}

// ScanBlock delivers whole blocks to callback, starting from the genesis block.
func (s *Service) ScanBlock(ctx context.Context, callback driver.BlockCallback) error {
	return s.runBlockScan(ctx, &fakeVault{}, callback)
}

// ScanBlockFrom delivers whole blocks to callback, starting from the given
// block number.
func (s *Service) ScanBlockFrom(ctx context.Context, block driver.BlockNum, callback driver.BlockCallback) error {
	return s.runBlockScan(ctx, &fakeVault{block: block}, callback)
}

// Scan delivers the transactions committed after txID to callback, one at a
// time and in block order, skipping any whose header type this Service was not
// configured to accept, any invalid envelope shadowed by a valid one with
// the same txID in its block (see committer.ShadowedEnvelopes), and any invalid
// transaction that does not parse. A valid transaction that does not parse ends
// the scan with an error. Passing an empty txID starts from the genesis block.
func (s *Service) Scan(ctx context.Context, txID string, callback driver.DeliveryCallback) error {
	return s.scanTransactions(ctx, &fakeVault{txID: txID}, callback)
}

// ScanFromBlock behaves like Scan but starts from the given block number
// instead of from a transaction ID.
func (s *Service) ScanFromBlock(ctx context.Context, block driver.BlockNum, callback driver.DeliveryCallback) error {
	return s.scanTransactions(ctx, &fakeVault{block: block}, callback)
}

// scanTransactions runs a block scan seeded by vault, unmarshalling each
// transaction in every delivered block and invoking callback for it, skipping
// any whose header type this Service was not configured to accept, any
// shadowed envelope, and any invalid transaction that does not parse.
func (s *Service) scanTransactions(ctx context.Context, vault *fakeVault, callback driver.DeliveryCallback) error {
	return s.runBlockScan(ctx, vault,
		func(_ context.Context, block *cb.Block) (bool, error) {
			shadowed := committer.ShadowedEnvelopes(block, s.isValid)
			for i, tx := range block.Data.Data {
				validationCode, err := validationCodeAt(block, i)
				if err != nil {
					return false, errors.Wrapf(err, "failed reading validation code on channel [%s]", s.channel)
				}
				if shadowed != nil && shadowed[i] {
					continue
				}

				// The block keeps invalid transactions, including ones the network
				// could not parse either. Skip such a transaction instead of failing
				// the block; only a valid one that does not parse is an error.
				valid := s.isValid(validationCode)
				_, _, channelHeader, err := protoutil.UnmarshalTx(tx)
				if err != nil {
					if !valid {
						logger.Debugf("skipping unparsable invalid tx [%d,%d]: %v", block.Header.Number, i, err)
						continue
					}
					return false, errors.Wrapf(err, "[%s] unmarshal valid tx [%d,%d] failed", s.channel, block.Header.Number, i)
				}

				if !s.acceptedHeaderTypes.Contains(cb.HeaderType(channelHeader.Type)) {
					continue
				}
				ptx, err := s.transactionManager.NewProcessedTransactionFromEnvelopeRaw(tx)
				if err != nil {
					if !valid {
						logger.Debugf("skipping unparsable invalid tx [%s] in block [%d]: %v", channelHeader.TxId, block.Header.Number, err)
						continue
					}
					return false, errors.Wrapf(err, "[%s] parse valid tx [%s] at [%d,%d] failed", s.channel, channelHeader.TxId, block.Header.Number, i)
				}

				stop, err := callback(&processedTransaction{
					txID:    ptx.TxID(),
					results: ptx.Results(),
					vc:      int32(validationCode),
					valid:   valid,
					env:     ptx.Envelope(),
				})
				if err != nil {
					// if an error occurred, stop processing
					return false, err
				}
				if stop {
					return true, nil
				}
				vault.txID = channelHeader.TxId
				logger.Debugf("commit transaction [%s] in block [%d]", channelHeader.TxId, block.Header.Number)
			}
			return false, nil
		})
}

// processedTransaction is the driver.ProcessedTransaction handed to a
// DeliveryCallback during a scan. vc is the transaction's entry in the block's
// validation flags, and valid is the Service's isValid verdict on it.
type processedTransaction struct {
	txID    driver.TxID
	results []byte
	vc      int32
	valid   bool
	env     []byte
}

func (p *processedTransaction) TxID() string {
	return p.txID
}

func (p *processedTransaction) Results() []byte {
	return p.results
}

func (p *processedTransaction) IsValid() bool {
	return p.valid
}

func (p *processedTransaction) Envelope() []byte {
	return p.env
}

func (p *processedTransaction) ValidationCode() int32 {
	return p.vc
}

// fakeVault is a stationary Vault used to seed a scan's start position. Unlike
// the real vault it is never advanced by the committer, so a scan always starts
// where the caller asked rather than where the node happens to have got to.
type fakeVault struct {
	txID  driver.TxID
	block driver.BlockNum
}

func (f *fakeVault) GetLastTxID(context.Context) (string, error) {
	return f.txID, nil
}

func (f *fakeVault) GetLastBlock(context.Context) (uint64, error) {
	return f.block, nil
}
