/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package committer

import (
	"context"
	"fmt"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rejection"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/internal/retry"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

const (
	channelConfigKey = "CHANNEL_CONFIG_ENV_BYTES"
	peerNamespace    = "_configtx"
)

var (
	// TODO: introduced due to a race condition in idemix.
	commitConfigMutex = &sync.Mutex{}
	logger            = logging.MustGetLogger()
	// ErrDiscardTX this error can be used to signal that a valid transaction should be discarded anyway
	ErrDiscardTX = errors.New("discard tx")
)

// Vault is the channel vault the committer records transaction outcomes in:
// a [driver.Vault] plus the methods only the commit pipeline calls.
type Vault interface {
	driver.Vault

	SetDiscarded(ctx context.Context, txID driver.TxID, message string) error

	// DiscardTx discards the transaction with the given transaction id.
	// If no error occurs, invoking Status on the same transaction id will return the Invalid flag.
	DiscardTx(ctx context.Context, txID driver.TxID, message string) error

	CommitTX(ctx context.Context, txID driver.TxID, block driver.BlockNum, index driver.TxNum) error

	RWSExists(ctx context.Context, id driver.TxID) bool
	Match(ctx context.Context, id driver.TxID, results []byte) error
}

// ListenerManager dispatches the finality events of the committed
// transactions to the listeners registered for them.
type ListenerManager interface {
	AddListener(txID driver.TxID, toAdd driver.FinalityListener) error
	RemoveListener(txID driver.TxID, toRemove driver.FinalityListener)
	// InvokeListeners notifies the listeners of event.TxID under ctx, the context of the
	// commit that produced event.
	InvokeListeners(ctx context.Context, event FinalityEvent)
	TxIDs() []driver.TxID
}

// FinalityEvent contains information about the finality of a given transaction.
type FinalityEvent struct {
	TxID              driver.TxID
	ValidationCode    driver.ValidationCode
	ValidationMessage string
	Block             driver.BlockNum
	IndexInBlock      driver.TxNum
	Err               error
}

type FabricFinality interface {
	IsFinal(ctx context.Context, txID string) error
}

type CommitTx struct {
	BlkNum driver.BlockNum
	TxNum  driver.TxNum
	TxID   driver.TxID
	Type   cb.HeaderType

	Raw      []byte
	Envelope *cb.Envelope
}

type TransactionHandler = func(ctx context.Context, block *cb.BlockMetadata, tx CommitTx) (*FinalityEvent, error)

// OrderingService receives the consensus type and orderer endpoints whenever
// the committer applies or reloads a channel config that lists orderers.
type OrderingService interface {
	Configure(consensusType string, orderers []*grpcconn.ConnectionConfig) error
}

// TxProcessor runs, on each namespace of a committed transaction, the processor
// registered for it.
type TxProcessor interface {
	// ProcessByID loads the read-write set of transaction txid on channel, from its
	// stored envelope or endorser transaction, and runs on each of its namespaces
	// the processor of that namespace. It does nothing for a transaction with
	// neither stored.
	ProcessByID(ctx context.Context, channel string, txid driver.TxID) error
}

type Committer struct {
	ConfigService config.Network
	ChannelConfig driver.ChannelConfig

	Vault           Vault
	EnvelopeService driver.EnvelopeService
	// ProcessNamespaces lists the namespaces whose transactions the committer
	// commits even when they are unknown to this node. After New, use only
	// ProcessNamespace and GetProcessNamespace, which may run while blocks
	// commit.
	ProcessNamespaces []string
	// namespacesLock guards ProcessNamespaces.
	namespacesLock     sync.RWMutex
	Ledger             driver.Ledger
	RWSetLoader        driver.RWSetLoader
	TxProcessor        TxProcessor
	MembershipService  membership.MembershipService
	OrderingService    OrderingService
	FabricFinality     FabricFinality
	metrics            *Metrics
	tracer             trace.Tracer
	TransactionManager driver.TransactionManager
	DependencyResolver DependencyResolver
	// Rejections counts envelope writes that conflict with a stored envelope.
	// When nil, the counts are discarded.
	Rejections *security.Rejections

	// configCaughtUp is set once catchUpConfig has succeeded. Only the
	// channel's block delivery calls Commit, one block at a time, so it needs
	// no lock.
	configCaughtUp bool

	events chan queuedEvent

	logger Logger

	// events
	FinalityManager *FinalityManager
	EventsPublisher vdriver.Publisher

	Handlers      map[cb.HeaderType]TransactionHandler
	QuietNotifier bool

	listeners      map[string][]chan queuedEvent
	mutex          sync.Mutex
	pollingTimeout time.Duration

	// commitBlock substitutes for one attempt at committing a block. It is nil in
	// production, where commitOnce runs the real path; a test sets it to drive
	// retryBlock's classification and budget without standing up a vault.
	commitBlock func(context.Context, *cb.Block) error
}

func New(
	configService config.Network,
	channelConfig driver.ChannelConfig,
	channelVault Vault,
	envelopeService driver.EnvelopeService,
	ledger driver.Ledger,
	rwSetLoader driver.RWSetLoader,
	txProcessor TxProcessor,
	eventsPublisher vdriver.Publisher,
	channelMembershipService membership.MembershipService,
	orderingService OrderingService,
	fabricFinality FabricFinality,
	transactionManager driver.TransactionManager,
	dependencyResolver DependencyResolver,
	quiet bool,
	listenerManager ListenerManager,
	tracerProvider tracing.Provider,
	metricsProvider metrics.Provider,
) *Committer {
	s := &Committer{
		ConfigService:      configService,
		ChannelConfig:      channelConfig,
		Vault:              channelVault,
		EnvelopeService:    envelopeService,
		ProcessNamespaces:  []string{},
		Ledger:             ledger,
		RWSetLoader:        rwSetLoader,
		TxProcessor:        txProcessor,
		MembershipService:  channelMembershipService,
		OrderingService:    orderingService,
		FinalityManager:    NewFinalityManager(listenerManager, logger, channelVault, tracerProvider, channelConfig.FinalityEventQueueWorkers(), driver.Valid, driver.Invalid),
		EventsPublisher:    eventsPublisher,
		FabricFinality:     fabricFinality,
		TransactionManager: transactionManager,
		DependencyResolver: dependencyResolver,
		QuietNotifier:      quiet,
		metrics:            NewMetrics(tracerProvider, metricsProvider, configService.NetworkName(), channelConfig.ID()),
		tracer:             tracerProvider.Tracer("committer", tracing.WithMetricsOpts(tracing.MetricsOpts{})),
		logger:             logger.Named(fmt.Sprintf("[%s:%s]", configService.NetworkName(), channelConfig.ID())),
		listeners:          map[string][]chan queuedEvent{},
		Handlers:           map[cb.HeaderType]TransactionHandler{},
		pollingTimeout:     channelConfig.CommitterPollingTimeout(),
		events:             make(chan queuedEvent, 2000),
	}
	s.Handlers[cb.HeaderType_CONFIG] = s.HandleConfig
	s.Handlers[cb.HeaderType_ENDORSER_TRANSACTION] = s.HandleEndorserTransaction
	return s
}

func (c *Committer) Start(ctx context.Context) error {
	c.logger.Infof("committer starting")
	go c.FinalityManager.Run(ctx)
	go c.runEventNotifiers(ctx)
	return nil
}

func (c *Committer) runEventNotifiers(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			c.logger.Infof("committer stopped")
			return
		case q := <-c.events:
			c.metrics.EventQueueLength.Add(-1)
			start := time.Now()
			c.notifyFinality(q.ctx, q.event) //nolint:contextcheck // q.ctx is the context of the commit that produced the event, carried across the queue
			c.metrics.NotifyFinalityDuration.Observe(time.Since(start).Seconds())

			start = time.Now()
			c.FinalityManager.Post(q.ctx, q.event) //nolint:contextcheck // q.ctx is the context of the commit that produced the event, carried across the queue
			c.metrics.PostFinalityDuration.Observe(time.Since(start).Seconds())
		}
	}
}

func (c *Committer) Status(ctx context.Context, txID driver.TxID) (driver.ValidationCode, string, error) {
	vc, message, err := c.Vault.Status(ctx, txID)
	if err != nil {
		return driver.Unknown, "", err
	}
	if vc == driver.Unknown {
		// give it a second chance
		exists, err := c.EnvelopeService.Exists(ctx, txID)
		if err != nil {
			return driver.Unknown, "", errors.WithMessagef(err, "failed checking stored envelope for [%s]", txID)
		}
		if exists {
			if err := c.extractStoredEnvelopeToVault(ctx, txID); err != nil {
				return driver.Unknown, "", errors.WithMessagef(err, "failed to extract stored envelope for [%s]", txID)
			}
			vc = driver.Busy
		}
	}
	return vc, message, nil
}

// ProcessNamespace adds nss to the namespaces the committer processes. It is
// safe to call while blocks commit.
func (c *Committer) ProcessNamespace(nss ...string) error {
	c.namespacesLock.Lock()
	defer c.namespacesLock.Unlock()
	c.ProcessNamespaces = append(c.ProcessNamespaces, nss...)
	return nil
}

func (c *Committer) processesNamespace(ns string) bool {
	c.namespacesLock.RLock()
	defer c.namespacesLock.RUnlock()
	return slices.Contains(c.ProcessNamespaces, ns)
}

// DiscardTx marks txID Invalid in the vault, recording message as the reason.
//
// If the vault holds the transaction's read-write set (opened locally, or loaded
// from a stored envelope by Status), the set is released, then the status is
// written. Otherwise only the status is written: the transaction is unknown to
// this node, or its set was released by an earlier attempt whose status write
// failed, or lost in a restart, so a retry still reaches Invalid. A Valid or
// Invalid transaction without a set is left unchanged. Any failure is returned,
// so a transient vault failure reaches the commit retry.
//
// A block that later marks the transaction valid overrides the discard:
// [Committer.CommitEndorserTransaction] commits it from the block envelope and
// the status becomes Valid, unless its ordered read-write set does not match
// the stored envelope. Until that block arrives the transaction is Invalid, and
// [Committer.IsFinal] and finality listeners report it as final.
func (c *Committer) DiscardTx(ctx context.Context, txID, message string) error {
	c.logger.Debugf("discarding transaction [%s] with message [%s]", txID, message)

	vc, _, err := c.Status(ctx, txID)
	if err != nil {
		return errors.WithMessagef(err, "failed getting tx's status in state db [%s]", txID)
	}
	if c.Vault.RWSExists(ctx, txID) {
		return errors.WithMessagef(c.Vault.DiscardTx(ctx, txID, message), "failed discarding tx [%s] in vault", txID)
	}
	if vc == driver.Valid || vc == driver.Invalid {
		c.logger.Debugf("transaction [%s] already has final status [%d], nothing to discard", txID, vc)
		return nil
	}
	return errors.WithMessagef(c.Vault.SetDiscarded(ctx, txID, message), "failed setting tx [%s] discarded in vault", txID)
}

// CommitTX commits the transaction txID at position indexInBlock of block to the
// vault. A transaction the vault already holds as Valid, for instance because
// another replica sharing the vault committed it, keeps its status and state, and
// nil is returned; a read-write set the vault holds for it is released. A
// transaction the vault holds as Invalid is an error.
func (c *Committer) CommitTX(ctx context.Context, txID string, block driver.BlockNum, indexInBlock driver.TxNum, envelope *cb.Envelope) (err error) {
	c.logger.Debugf("Committing transaction [%s,%d,%d]", txID, block, indexInBlock)
	defer c.logger.Debugf("Committing transaction [%s,%d,%d] done [%s]", txID, block, indexInBlock, err)

	vc, _, err := c.Status(ctx, txID)
	if err != nil {
		return errors.WithMessagef(err, "failed getting tx's status in state db [%s]", txID)
	}
	switch vc {
	case driver.Valid:
		c.logger.Debugf("[%s] is already valid", txID)
		c.releaseRWSet(ctx, txID, block, indexInBlock)
		return nil
	case driver.Invalid:
		// This should generate a panic
		c.logger.Debugf("[%s] is invalid", txID)
		return errors.Errorf("[%s] is invalid", txID)
	case driver.Unknown:
		return c.commitUnknown(ctx, txID, block, indexInBlock, envelope)
	case driver.Busy:
		return c.commitBusyTx(ctx, txID, block, indexInBlock, envelope)
	default:
		return errors.Errorf("invalid status code [%d] for [%s]", vc, txID)
	}
}

// releaseRWSet unmaps the read-write set of txID, which the vault holds as Valid,
// through Vault.CommitTX: the vault store skips the writes of a Valid
// transaction. A failure is only logged, since the transaction is committed.
func (c *Committer) releaseRWSet(ctx context.Context, txID string, block driver.BlockNum, indexInBlock driver.TxNum) {
	if !c.Vault.RWSExists(ctx, txID) {
		return
	}
	if err := c.Vault.CommitTX(ctx, txID, block, indexInBlock); err != nil {
		c.logger.Warnf("failed committing [%s], which is already valid, while releasing its read-write set: %v", txID, err)
	}
}

func (c *Committer) AddFinalityListener(_ context.Context, txID string, listener driver.FinalityListener) error {
	return c.FinalityManager.AddListener(txID, listener)
}

func (c *Committer) RemoveFinalityListener(_ context.Context, txID string, listener driver.FinalityListener) error {
	c.FinalityManager.RemoveListener(txID, listener)
	return nil
}

// Commit commits the transactions in the block passed as argument.
//
// A transient failure — storage contention, a lost database connection, an
// expired context, a read-write set a view on this node still holds open — is
// retried here, on this same block, because this is the component that can tell
// a fault worth retrying from one that will never clear: it owns the vault, the
// membership service and the channel configuration.
// Committing a block again is safe: CommitEndorserTransaction skips transactions
// already marked valid, a transaction Fabric found invalid stays invalid, and
// CommitConfig does not reapply a configuration this process already holds.
//
// The error returned is therefore final. Retrying it will not help, and a caller
// driving the commit — the channel's block delivery — should stop rather than
// inspect it. Every failure is counted before it is returned, so a stopped stream
// shows up as a fault rather than as an absence of traffic.
//
// A commit that ends because ctx ended is not counted. The caller's context ends
// when the delivery stops or the node shuts down, which is a deliberate stop
// rather than a fault, so counting it would raise the same alert as a channel that
// can no longer commit. The block is committed again once delivery resumes.
func (c *Committer) Commit(ctx context.Context, block *cb.Block) error {
	newCtx, span := c.metrics.Commits.Start(ctx, "commit_block")
	defer span.End()

	err := c.retryBlock(newCtx, block)
	if err == nil {
		return nil
	}

	// Matched on the cause as well as on ctx: a deterministic failure that happens
	// to return while the node shuts down is still a fault and is counted.
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		c.logger.Debugf("commit of block [%d] stopped because its context ended: [%v]",
			block.GetHeader().GetNumber(), err)
		return err
	}

	class := classify(err)
	c.metrics.CommitFailures.With(failureClassLabel, class.String()).Add(1)
	return errors.WithMessagef(err, "not retrying, failure class [%s]", class)
}

// retryBlock commits a block, retrying while the failure classifies as
// transient. It returns nil once the block is committed, or the error that ended
// the attempts.
//
// Two kinds of transient failure are retried differently:
//
//   - A lost database connection is retried until the block commits or ctx ends,
//     waiting between attempts with exponential backoff and full jitter, starting
//     at the retry delay and capped at maxConnectionLostDelay. A missing database
//     says nothing about the block, so no budget would be right for every outage;
//     ending ctx is what stops these retries.
//   - Every other transient failure, such as contention, is retried at most
//     `retries` times, with the retry delay between attempts. A fault that does
//     not clear within that budget is unlikely to be transient, and retrying it
//     forever would be a silent stall. Exhausting the budget wraps the last error
//     in ErrRetriesExhausted so that it escalates out of the retry class, keeping
//     the original cause matchable underneath.
//
// Attempts lost to the connection do not count against the budget, so a block
// whose failures alternate between the two kinds gets the full budget for its
// contention failures however long the outage lasts.
func (c *Committer) retryBlock(ctx context.Context, block *cb.Block) error {
	blockNum := block.GetHeader().GetNumber()
	retries, retrySleep := c.retryPolicy()

	// abandon reports that the caller gave up before the block committed. Wrapped in
	// ErrRetriesExhausted so classify escalates out of classRetry — the cancelled
	// context would otherwise classify as retryable and leak that class to a caller
	// promised a final error. Both causes stay matchable.
	abandon := func(lastErr error) error {
		cause := ctx.Err()
		if lastErr != nil {
			cause = errors.Join(ctx.Err(), lastErr)
		}
		return errors.Wrapf(errors.Join(ErrRetriesExhausted, cause), "block [%d] abandoned", blockNum)
	}

	var err error
	// nextConnDelay is created on the first lost connection and kept for the rest
	// of the block, so the delay keeps growing across an outage even when other
	// failures come in between.
	var nextConnDelay func() time.Duration
	budgeted := 0
	for attempt := 1; ; attempt++ {
		// Checked before every attempt, including the first: a caller that has
		// already given up must not have this block committed on the way out, and
		// a zero retry delay would otherwise let the wait below fall straight
		// through to another attempt.
		if ctx.Err() != nil {
			return abandon(err)
		}

		err = c.commitOnce(ctx, block)
		if classify(err) != classRetry {
			return err
		}

		delay := retrySleep
		switch {
		case errors.Is(err, vstore.ErrConnectionLost):
			if nextConnDelay == nil {
				nextConnDelay = retry.NewBackoffRunner(retry.Infinitely, retrySleep, maxConnectionLostDelay).NextDelay
			}
			delay = nextConnDelay()
		case budgeted == retries:
			// Wrapped rather than formatted in, so both stay matchable by errors.Is:
			// ErrRetriesExhausted for the class, and whatever failed for the cause.
			// The repo's errors.Wrapf is cockroachdb's and does not implement %w.
			return errors.Wrapf(
				errors.Join(ErrRetriesExhausted, err),
				"block [%d] failed after [%d] attempts, budget of [%d] retries exhausted", blockNum, attempt, retries,
			)
		default:
			budgeted++
		}

		c.metrics.CommitRetries.Add(1)
		c.logger.Warnf("retrying block [%d] in [%v] after transient commit failure, attempt [%d], budgeted retries [%d/%d]: [%v]",
			blockNum, delay, attempt, budgeted, retries, err)
		select {
		case <-ctx.Done():
			return abandon(err)
		case <-time.After(delay):
		}
	}
}

// commitOnce makes a single attempt at committing every transaction in the block,
// through commitBlock when a test has substituted one.
func (c *Committer) commitOnce(ctx context.Context, block *cb.Block) error {
	if c.commitBlock != nil {
		return c.commitBlock(ctx, block)
	}
	return c.commitBlockOnce(ctx, block)
}

// commitBlockOnce makes a single attempt at committing every transaction in the
// block.
func (c *Committer) commitBlockOnce(ctx context.Context, block *cb.Block) error {
	txs, err := unmarshalTxs(block)
	if err != nil {
		return errors.Wrapf(err, "[%s] unmarshal tx failed", c.ChannelConfig.ID())
	}

	if !c.configCaughtUp {
		if err := c.catchUpConfig(ctx); err != nil {
			return errors.WithMessage(err, "failed catching up on config transactions")
		}
		c.configCaughtUp = true
	}

	if shadowed := ShadowedEnvelopes(block, IsFabricValid); shadowed != nil {
		txs = slices.DeleteFunc(txs, func(tx CommitTx) bool { return shadowed[tx.TxNum] })
	}
	resolvedTxs := c.DependencyResolver.Resolve(txs)

	return c.commitTxs(ctx, resolvedTxs, block.Metadata)
}

// IsFabricValid reports whether code, an entry of a Fabric block's validation
// flags, is TxValidationCode VALID.
func IsFabricValid(code uint8) bool {
	return pb.TxValidationCode(code) == pb.TxValidationCode_VALID
}

// ShadowedEnvelopes reports, for each envelope of block, whether it is shadowed:
// an envelope of any header type that is invalid, whose txID a valid endorser
// transaction in the same block carries. isValid tells from an entry of the
// block's validation flags whether its envelope is valid; on Fabric it is
// IsFabricValid. The verdict of a txID in a block is that of its valid envelope
// if the block has one, and otherwise that of its first envelope, so a shadowed
// envelope must be ignored.
//
// Fabric records a txID for duplicate detection within a block only for a valid
// endorser transaction. Anyone who knows a txID can therefore have an invalid
// envelope carrying it, of the endorser or any other type, ordered ahead of the
// honest one, and the honest envelope still validates. The committer,
// delivery.DeliverReceive, delivery scans, the delivery-based listener manager
// and ledger.Ledger.GetTransactionByID apply this rule, so the forgery cannot
// make a committed transaction look invalid on them.
//
// An index beyond the validation flags counts as invalid. Only a valid endorser
// transaction shadows another envelope, and an envelope that does not parse is
// never shadowed; callers handle it as they would without this rule.
// ShadowedEnvelopes returns nil when no envelope is shadowed, including when the
// block has no validation flags.
func ShadowedEnvelopes(block *cb.Block, isValid func(code uint8) bool) []bool {
	metadata := block.GetMetadata().GetMetadata()
	if len(metadata) <= int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		return nil
	}
	flags := metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER]
	data := block.GetData().GetData()
	valid := func(i int) bool {
		return i < len(flags) && isValid(flags[i])
	}
	// Only a block mixing valid and invalid envelopes can shadow one; skip
	// parsing all others.
	hasValid, hasInvalid := false, len(flags) < len(data)
	for i := range flags {
		if valid(i) {
			hasValid = true
		} else {
			hasInvalid = true
		}
	}
	if !hasValid || !hasInvalid {
		return nil
	}

	// txIDs holds the txID of each envelope that parses; nil marks the others.
	txIDs := make([]*string, len(data))
	validIDs := map[string]bool{}
	for i, tx := range data {
		_, _, chdr, err := protoutil.UnmarshalTx(tx)
		if err != nil {
			continue
		}
		txIDs[i] = &chdr.TxId
		if valid(i) && cb.HeaderType(chdr.Type) == cb.HeaderType_ENDORSER_TRANSACTION {
			validIDs[chdr.TxId] = true
		}
	}
	var shadowed []bool
	for i, txID := range txIDs {
		if txID != nil && !valid(i) && validIDs[*txID] {
			if shadowed == nil {
				shadowed = make([]bool, len(data))
			}
			shadowed[i] = true
		}
	}
	return shadowed
}

func (c *Committer) commitTxs(ctx context.Context, parallelizableTxGroups ParallelExecutable[SerialExecutable[CommitTx]], blockMetadata *cb.BlockMetadata) error {
	start := time.Now()
	var eg errgroup.Group
	eg.SetLimit(c.ChannelConfig.CommitParallelism())
	for _, txGroup := range parallelizableTxGroups {
		txs := txGroup
		eg.Go(func() error {
			for _, tx := range txs {
				newCtx, span := c.metrics.Commits.Start(ctx, "commit_tx")
				span.AddEvent("create_finality_event")

				start := time.Now()
				if handler, ok := c.Handlers[tx.Type]; !ok {
					c.logger.Debugf("[%s] Received unhandled transaction type: %s", c.ChannelConfig.ID(), tx.Type)
					c.metrics.HandlerDuration.With("status", "not_found").Observe(time.Since(start).Seconds())
					span.End()
				} else if event, err := handler(newCtx, blockMetadata, tx); err != nil {
					span.End()
					c.metrics.HandlerDuration.With("status", "failure").Observe(time.Since(start).Seconds())
					return errors.Wrapf(err, "failed calling handler for tx [%s]", tx.TxID)
				} else if event == nil {
					logger.Debugf("Ignore tx [%d:%d] [%s]", tx.BlkNum, tx.TxNum, tx.TxID)
				} else {
					c.logger.Debugf("commit transaction [%s] in filteredBlock [%d]", event.TxID, tx.BlkNum)
					span.AddEvent("call_finality_notifiers")
					c.metrics.HandlerDuration.With("status", "successful").Observe(time.Since(start).Seconds())
					start := time.Now()
					c.events <- queuedEvent{ctx: ctx, event: *event}
					c.metrics.EventQueueDuration.Observe(time.Since(start).Seconds())
					c.metrics.EventQueueLength.Add(1)
					span.End()
				}
			}
			return nil
		})
	}
	err := eg.Wait()
	c.metrics.BlockCommitDuration.Observe(time.Since(start).Seconds())
	return err
}

func unmarshalTxs(block *cb.Block) ([]CommitTx, error) {
	txs := make([]CommitTx, len(block.Data.Data))
	for i, tx := range block.Data.Data {
		env, _, chdr, err := protoutil.UnmarshalTx(tx)
		if err != nil {
			return nil, errors.Wrap(err, "unmarshal tx failed")
		}
		txs[i] = CommitTx{
			BlkNum:   block.Header.Number,
			TxNum:    uint64(i),
			TxID:     chdr.TxId,
			Type:     cb.HeaderType(chdr.Type),
			Raw:      tx,
			Envelope: env,
		}
	}
	return txs, nil
}

// IsFinal waits until the transaction txID is final, or until ctx is done. It
// returns nil if the transaction is valid, and an error wrapping
// [driver.ErrTransactionInvalid] if the vault, a finality event or the peer
// asked for a transaction the vault does not know reports it invalid. If ctx is
// done first, it returns an error wrapping ctx's error; if the channel's
// finality timeout elapses, one wrapping [driver.ErrFinalityTimeout].
func (c *Committer) IsFinal(ctx context.Context, txID string) error {
	c.logger.Debugf("Is [%s] final?", txID)

	lastStatus := driver.Unknown
	for iter := 0; iter < c.ChannelConfig.CommitterFinalityNumRetries(); iter++ {
		vd, _, err := c.Status(ctx, txID)
		if err != nil {
			return errors.WithMessagef(err, "failed getting transaction status from vault [%s]", txID)
		}
		lastStatus = vd

		switch vd {
		case driver.Valid:
			c.logger.Debugf("Tx [%s] is valid", txID)
			return nil
		case driver.Invalid:
			c.logger.Debugf("Tx [%s] is not valid", txID)
			return errors.Wrapf(driver.ErrTransactionInvalid, "transaction [%s] is not valid", txID)
		case driver.Busy:
			c.logger.Debugf("Tx [%s] is known", txID)
			if iter < c.ChannelConfig.CommitterFinalityNumRetries()-1 {
				if err := retry.Sleep(ctx, c.ChannelConfig.CommitterFinalityUnknownTXTimeout()); err != nil {
					return errors.Wrapf(err, "stopped waiting for finality of [%s], last known status [%s]", txID, vd.String())
				}
			}
			continue
		case driver.Unknown:
			if iter <= 1 {
				c.logger.Debugf("Tx [%s] is unknown with no deps, wait a bit and retry [%d]", txID, iter)
				if err := retry.Sleep(ctx, c.ChannelConfig.CommitterFinalityUnknownTXTimeout()); err != nil {
					return errors.Wrapf(err, "stopped waiting for finality of [%s], last known status [%s]", txID, vd.String())
				}
			}
			if logger.IsEnabledFor(logging.DebugLevel) {
				c.logger.Debugf("Tx [%s] is unknown with no deps, remote check [%d][%s]", txID, iter, debug.Stack())
			}
			err := c.FabricFinality.IsFinal(ctx, txID)
			if err == nil {
				c.logger.Debugf("Tx [%s] is final, remote check succeeded", txID)
				return nil
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return errors.Wrapf(ctxErr, "stopped waiting for finality of [%s], last known status [%s]", txID, vd.String())
			}

			if vd, _, err2 := c.Status(ctx, txID); err2 == nil && vd == driver.Unknown {
				c.logger.Debugf("Tx [%s] is not final remotely, return [%s], [%d][%s]", txID, err, vd, err2)
				if errors.Is(err, context.DeadlineExceeded) {
					// The remote check gave up at the finality timeout.
					return errors.Wrapf(driver.ErrFinalityTimeout, "remote finality check of [%s] timed out (%s), last known status [%s]", txID, err, vd.String())
				}
				return err
			}
		default:
			return errors.Errorf("invalid status code, got [%s]", vd.String())
		}
	}

	c.logger.Debugf("Tx [%s] start listening...", txID)
	// Listen to the event
	return c.listenTo(ctx, txID, c.ChannelConfig.CommitterWaitForEventTimeout(), lastStatus)
}

// GetProcessNamespace returns a copy of the namespaces the committer
// processes.
func (c *Committer) GetProcessNamespace() []string {
	c.namespacesLock.RLock()
	defer c.namespacesLock.RUnlock()
	return slices.Clone(c.ProcessNamespaces)
}

func (c *Committer) addListener(txID string, ch chan queuedEvent) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	ls, ok := c.listeners[txID]
	if !ok {
		ls = []chan queuedEvent{}
		c.listeners[txID] = ls
	}
	ls = append(ls, ch)
	c.listeners[txID] = ls
}

func (c *Committer) deleteListener(txID string, ch chan queuedEvent) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	ls, ok := c.listeners[txID]
	if !ok {
		return
	}
	for i, l := range ls {
		if l == ch {
			ls = append(ls[:i], ls[i+1:]...)
			c.listeners[txID] = ls
			return
		}
	}
}

func (c *Committer) notifyFinality(ctx context.Context, event FinalityEvent) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if event.Err != nil && !c.QuietNotifier {
		c.logger.Debugf("An error occurred for tx [%s], event: [%v]", event.TxID, event)
	}

	listeners := c.listeners[event.TxID]
	c.logger.DebugfContext(ctx, "Notify the finality of [%s] to [%d] listeners, event: [%v]", event.TxID, len(listeners), event)
	for _, listener := range listeners {
		listener <- queuedEvent{ctx: ctx, event: event}
	}
}

// notifyChaincodeListeners notifies the chaincode event to the registered chaincode listeners.
func (c *Committer) notifyChaincodeListeners(ctx context.Context, event *driver.ChaincodeEvent) {
	c.EventsPublisher.Publish(ctx, event)
}

// listenTo waits up to timeout for the finality of txID. lastStatus is the vault
// status the caller last observed; it is updated on every poll and named in the
// returned error. The error wraps ctx.Err() if ctx is done first, and
// driver.ErrFinalityTimeout if the timeout elapses.
func (c *Committer) listenTo(ctx context.Context, txID string, timeout time.Duration, lastStatus driver.ValidationCode) error {
	_, span := c.tracer.Start(ctx, "listen_for_transaction")
	defer span.End()

	c.logger.Debugf("Listen to finality of [%s]", txID)

	// notice that adding the listener can happen after the event we are looking for has already happened
	// therefore we need to check more often before the timeout happens
	ch := make(chan queuedEvent, 100)
	c.addListener(txID, ch)
	defer c.deleteListener(txID, ch)

	iterations := int(timeout.Milliseconds() / c.pollingTimeout.Milliseconds())
	if iterations == 0 {
		iterations = 1
	}
	for i := 0; i < iterations; i++ {
		timeout := time.NewTimer(c.pollingTimeout)

		stop := false
		select {
		case <-ctx.Done():
			timeout.Stop()
			stop = true
		case q := <-ch:
			span.AddEvent("receive_channel_result")
			span.AddLink(trace.LinkFromContext(q.ctx))                                                  //nolint:contextcheck // q.ctx is the finality event's own originating context (from the block-commit pipeline that produced it), linked here only for trace correlation; listenTo's own ctx (used above for ctx.Done()) is unrelated to when/how the tx was actually committed
			c.logger.DebugfContext(q.ctx, "Got an answer to finality of [%s]: [%s]", txID, q.event.Err) //nolint:contextcheck // same as above: log against the event's originating context for correlation, not listenTo's ctx
			timeout.Stop()
			return q.event.Err
		case <-timeout.C:
			span.AddEvent("check_vault_status")
			timeout.Stop()
			c.logger.Debugf("Got a timeout for finality of [%s], check the status", txID)
			vd, _, err := c.Status(ctx, txID)
			if err == nil {
				lastStatus = vd
				switch vd {
				case driver.Valid:
					c.logger.Debugf("Listen to finality of [%s]. VALID", txID)
					return nil
				case driver.Invalid:
					c.logger.Debugf("Listen to finality of [%s]. NOT VALID", txID)
					return errors.Wrapf(driver.ErrTransactionInvalid, "transaction [%s] is not valid", txID)
				}
			}
			c.logger.Debugf("Is [%s] final? not available yet, wait [err:%s, vc:%d]", txID, err, vd)
		}
		if stop {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return errors.Wrapf(err, "stopped listening to transaction [%s], last known status [%s]", txID, lastStatus.String())
	}
	c.logger.Debugf("Is [%s] final? Failed to listen to transaction for timeout", txID)
	return errors.Wrapf(driver.ErrFinalityTimeout, "failed to listen to transaction [%s] for timeout, last known status [%s]", txID, lastStatus.String())
}

func (c *Committer) applyConfigCommit(ctx context.Context, txID driver.TxID, blockNumber driver.BlockNum, seq driver.TxNum, envelope []byte) error {
	c.logger.Debugf("[Channel: %s] commit config transaction number [bn:%d][seq:%d]", c.ChannelConfig.ID(), blockNumber, seq)

	rws, err := c.Vault.NewRWSet(ctx, txID)
	if err != nil {
		return errors.Wrap(err, "cannot create rws for configtx")
	}
	defer rws.Done()

	key, err := vstore.CreateCompositeKey(channelConfigKey, []string{strconv.FormatUint(seq, 10)})
	if err != nil {
		return errors.Wrap(err, "cannot create configtx rws key")
	}
	if err := rws.SetState(ctx, peerNamespace, key, envelope); err != nil {
		return errors.Wrap(err, "failed setting configtx state in rws")
	}
	rws.Done()
	// No discard on failure: the configuration is already in force, and the
	// config tx left Busy lets CommitConfig try again on retry or replay.
	if err := c.CommitTX(ctx, txID, blockNumber, 0, nil); err != nil {
		return errors.Wrap(err, "failed committing configtx rws")
	}
	return nil
}

func (c *Committer) commitBusyTx(ctx context.Context, txID string, block, indexInBlock uint64, envelope *cb.Envelope) error {
	// This is a normal transaction, validated by Fabric.
	// Commit it cause Fabric says it is valid.
	c.logger.DebugfContext(ctx, "[%s] committing", txID)

	// Match rwsets if envelope is not empty
	if envelope != nil {
		c.logger.DebugfContext(ctx, "[%s] matching rwsets", txID)

		pt, headerType, err := c.TransactionManager.NewProcessedTransactionFromEnvelopePayload(envelope.Payload)
		if err != nil && headerType == -1 {
			return errors.WithMessagef(err, "[%s] failed to unmarshal envelope", txID)
		}
		if headerType == int32(cb.HeaderType_ENDORSER_TRANSACTION) {
			envExists := false
			if !c.Vault.RWSExists(ctx, txID) {
				if envExists, err = c.EnvelopeService.Exists(ctx, txID); err != nil {
					return errors.WithMessagef(err, "failed checking stored envelope for [%s]", txID)
				}
			}
			if envExists {
				// Then match rwsets
				c.logger.DebugfContext(ctx, "Extract stored env to vault")
				if err := c.extractStoredEnvelopeToVault(ctx, txID); err != nil {
					return errors.WithMessage(err, "failed to load stored envelope into the vault")
				}
				c.logger.DebugfContext(ctx, "Match RWSet")
				if err := c.Vault.Match(ctx, txID, pt.Results()); err != nil {
					// A set a view opened after the load is not a mismatch.
					if errors.Is(err, vault.ErrRWSetOpen) {
						return errors.WithMessagef(err, "failed matching rwset of [%s]", txID)
					}
					// HandleEndorserTransaction discards the transaction and logs only at Debug,
					// so this line is the only report that a valid transaction was discarded.
					c.logger.Warnf("[%s] rwsets do not match [%s]", txID, err)
					return errors.Wrapf(ErrDiscardTX, "[%s] rwsets do not match [%s]", txID, err)
				}
			} else {
				// Store it
				envelopeRaw, err := proto.Marshal(envelope)
				if err != nil {
					return errors.WithMessagef(err, "failed to store unknown envelope for [%s]", txID)
				}
				if err := c.storeEnvelope(ctx, txID, envelopeRaw); err != nil {
					return err
				}
				rws, _, err := c.RWSetLoader.GetRWSetFromEnv(ctx, txID)
				if err != nil {
					return errors.WithMessagef(err, "failed to get rws from envelope [%s]", txID)
				}
				rws.Done()
			}
		}
	}

	// Post-Processes
	c.logger.DebugfContext(ctx, "[%s] post process rwset", txID)

	if err := c.postProcessTx(ctx, txID); err != nil {
		// This should generate a panic
		return err
	}

	// Commit
	c.logger.DebugfContext(ctx, "[%s] commit in vault", txID)
	if err := c.Vault.CommitTX(ctx, txID, block, indexInBlock); err != nil {
		// This should generate a panic
		return err
	}

	return nil
}

// storeEnvelope stores the envelope of a transaction Fabric found valid. When a
// different envelope is already stored under txID, it reports a store conflict
// and returns an error wrapping [ErrDiscardTX], so only this transaction is
// discarded and the channel keeps committing.
func (c *Committer) storeEnvelope(ctx context.Context, txID string, envelopeRaw []byte) error {
	err := c.EnvelopeService.StoreEnvelope(ctx, txID, envelopeRaw)
	if errors.Is(err, vstore.ErrConflict) {
		c.Rejections.Report(ctx, security.Rejection{Kind: rejection.KindStoreConflict, Ref: txID, Reason: "a different envelope is stored under this txID"})
		return &storeConflict{txID: txID, err: err}
	}
	if err != nil {
		return errors.WithMessagef(err, "failed to store unknown envelope for [%s]", txID)
	}
	return nil
}

// storeConflict is the error of a valid transaction whose envelope conflicts
// with the stored one. It wraps both [ErrDiscardTX] and the store's error,
// which wraps [vstore.ErrConflict], and has a one-line message, which
// HandleEndorserTransaction uses as the validation message.
type storeConflict struct {
	txID string
	err  error
}

func (s *storeConflict) Error() string {
	return fmt.Sprintf("[%s] store conflict: %s", s.txID, s.err)
}

func (s *storeConflict) Unwrap() []error { return []error{ErrDiscardTX, s.err} }

func (c *Committer) commitUnknown(ctx context.Context, txID string, block, indexInBlock uint64, envelope *cb.Envelope) error {
	// if an envelope exists for the passed txID, then commit it
	exists, err := c.EnvelopeService.Exists(ctx, txID)
	if err != nil {
		return errors.WithMessagef(err, "failed checking stored envelope for [%s]", txID)
	}
	if exists {
		return c.commitStoredEnvelope(ctx, txID, block, indexInBlock)
	}

	var envelopeRaw []byte
	if envelope != nil {
		// Store it
		envelopeRaw, err = proto.Marshal(envelope)
		if err != nil {
			return errors.WithMessagef(err, "failed to store unknown envelope for [%s]", txID)
		}
	} else {
		// fetch envelope and store it
		envelopeRaw, err = c.fetchEnvelope(ctx, txID)
		if err != nil {
			return errors.WithMessagef(err, "failed getting rwset for tx [%s]", txID)
		}
	}

	// shall we commit this unknown envelope
	// A transient failure is returned so the block is retried; any other
	// failure, like a rejection, skips a transaction this node does not track.
	if ok, err := c.filterUnknownEnvelope(ctx, txID, envelopeRaw); err != nil || !ok {
		if classify(err) == classRetry {
			return errors.WithMessagef(err, "failed filtering unknown envelope [%s]", txID)
		}
		c.logger.Debugf("[%s] unknown envelope will not be processed [%t,%v]", txID, ok, err)
		return nil
	}

	if err := c.storeEnvelope(ctx, txID, envelopeRaw); err != nil {
		return err
	}
	rws, _, err := c.RWSetLoader.GetRWSetFromEnv(ctx, txID)
	if err != nil {
		return errors.WithMessagef(err, "failed to get rws from envelope [%s]", txID)
	}
	rws.Done()
	return c.commitBusyTx(ctx, txID, block, indexInBlock, envelope)
}

func (c *Committer) commitStoredEnvelope(ctx context.Context, txID string, block, indexInBlock uint64) error {
	c.logger.Debugf("found envelope for transaction [%s], committing it...", txID)
	if err := c.extractStoredEnvelopeToVault(ctx, txID); err != nil {
		return err
	}
	// commit
	return c.commitBusyTx(ctx, txID, block, indexInBlock, nil)
}

func (c *Committer) fetchEnvelope(ctx context.Context, txID string) ([]byte, error) {
	pt, err := c.Ledger.GetTransactionByID(ctx, txID)
	if err != nil {
		return nil, errors.WithMessagef(err, "failed fetching tx [%s]", txID)
	}
	if !pt.IsValid() {
		return nil, errors.Errorf("fetched tx [%s] should have been valid, instead it is [%s]", txID, pb.TxValidationCode_name[pt.ValidationCode()])
	}
	return pt.Envelope(), nil
}

func (c *Committer) filterUnknownEnvelope(ctx context.Context, txID string, envelope []byte) (bool, error) {
	rws, _, err := c.RWSetLoader.GetInspectingRWSetFromEnv(ctx, txID, envelope)
	if err != nil {
		return false, errors.WithMessagef(err, "failed to get rws from envelope [%s]", txID)
	}
	defer rws.Done()

	// check namespaces
	c.logger.DebugfContext(ctx, "[%s] contains namespaces [%v] or `initialized` key", txID, rws.Namespaces())
	for _, ns := range rws.Namespaces() {
		if c.processesNamespace(ns) {
			c.logger.Debugf("[%s] contains namespaces [%v], select it", txID, rws.Namespaces())
			return true, nil
		}

		// search a read dependency on a key containing "initialized"
		for pos := 0; pos < rws.NumReads(ns); pos++ {
			k, err := rws.GetReadKeyAt(ns, pos)
			if err != nil {
				return false, errors.WithMessagef(err, "Error reading key at [%d]", pos)
			}
			if strings.Contains(k, "initialized") {
				c.logger.Debugf("[%s] contains 'initialized' key [%v] in [%s], select it", txID, ns, rws.Namespaces())
				return true, nil
			}
		}
	}

	status, _, err := c.Status(ctx, txID)
	if err != nil {
		return false, err
	}
	return status == driver.Busy, nil
}

func (c *Committer) extractStoredEnvelopeToVault(ctx context.Context, txID driver.TxID) error {
	rws, _, err := c.RWSetLoader.GetRWSetFromEnv(ctx, txID)
	// The endorser transaction would fail on the open set too; keep the cause.
	if errors.Is(err, vault.ErrRWSetOpen) {
		return errors.WithMessagef(err, "failed to extract rws from envelope [%s]", txID)
	}
	if err != nil {
		// If another replica of the same node created the RWSet
		rws, _, err = c.RWSetLoader.GetRWSetFromETx(ctx, txID)
		if err != nil {
			return errors.WithMessagef(err, "failed to extract rws from envelope and etx [%s]", txID)
		}
	}
	rws.Done()
	return nil
}

func (c *Committer) postProcessTx(ctx context.Context, txID driver.TxID) error {
	if err := c.TxProcessor.ProcessByID(ctx, c.ChannelConfig.ID(), txID); err != nil {
		// This should generate a panic
		return err
	}
	return nil
}
