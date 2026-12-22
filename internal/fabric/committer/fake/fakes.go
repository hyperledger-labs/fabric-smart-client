/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fake

import (
	"context"
	"errors"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/membership"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/metrics"
	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type ConfigService struct {
	config.Network
	NetworkNameValue string
	PeerAddress      string
}

func (s *ConfigService) NetworkName() string {
	if s.NetworkNameValue == "" {
		return "test-network"
	}
	return s.NetworkNameValue
}

func (s *ConfigService) PickPeer(config.PeerFunctionType) *grpcconn.ConnectionConfig {
	addr := s.PeerAddress
	if addr == "" {
		addr = "peer0.test.net:7051"
	}
	return &grpcconn.ConnectionConfig{Address: addr}
}

type ChannelConfig struct {
	driver.ChannelConfig
	IDValue                  string
	CommitParallelismValue   int
	FinalityRetries          int
	FinalityUnknownTimeout   time.Duration
	WaitForEventTimeout      time.Duration
	FinalityEventQueueWorker int
	PollingTimeout           time.Duration
	Retries                  int
	RetrySleep               time.Duration
}

// CommitRetries reports the retry budget. The zero value means no retry, which
// keeps every test that does not care about retrying on a single attempt.
func (c *ChannelConfig) CommitRetries() int { return c.Retries }

// CommitRetrySleep reports the wait between attempts. The zero value means no
// wait, so a test that does exercise retrying does not sleep.
func (c *ChannelConfig) CommitRetrySleep() time.Duration { return c.RetrySleep }

func (c *ChannelConfig) CommitterPollingTimeout() time.Duration {
	return c.PollingTimeout
}

func (c *ChannelConfig) ID() string {
	if c.IDValue == "" {
		return "testchannel"
	}
	return c.IDValue
}

func (c *ChannelConfig) CommitParallelism() int {
	if c.CommitParallelismValue == 0 {
		return 1
	}
	return c.CommitParallelismValue
}

func (c *ChannelConfig) CommitterFinalityNumRetries() int {
	if c.FinalityRetries == 0 {
		return 1
	}
	return c.FinalityRetries
}

func (c *ChannelConfig) CommitterFinalityUnknownTXTimeout() time.Duration {
	return c.FinalityUnknownTimeout
}

func (c *ChannelConfig) CommitterWaitForEventTimeout() time.Duration {
	if c.WaitForEventTimeout == 0 {
		return 10 * time.Millisecond
	}
	return c.WaitForEventTimeout
}

func (c *ChannelConfig) FinalityEventQueueWorkers() int {
	if c.FinalityEventQueueWorker == 0 {
		return 1
	}
	return c.FinalityEventQueueWorker
}

type Publisher struct {
	Events []vdriver.Event
}

func (p *Publisher) Publish(_ context.Context, event vdriver.Event) {
	p.Events = append(p.Events, event)
}

type Vault struct {
	driver.Vault
	StatusFn       func(context.Context, driver.TxID) (driver.ValidationCode, string, error)
	SetDiscardedFn func(context.Context, driver.TxID, string) error
	DiscardTxFn    func(context.Context, driver.TxID, string) error
	CommitTxFn     func(context.Context, driver.TxID, driver.BlockNum, driver.TxNum) error
	NewRWSetFn     func(context.Context, driver.TxID) (driver.RWSet, error)
	RWSExistsFn    func(context.Context, driver.TxID) bool
	MatchFn        func(context.Context, driver.TxID, []byte) error
}

func (v *Vault) Status(ctx context.Context, txID driver.TxID) (driver.ValidationCode, string, error) {
	if v.StatusFn == nil {
		return driver.Unknown, "", nil
	}
	return v.StatusFn(ctx, txID)
}

func (v *Vault) SetDiscarded(ctx context.Context, txID driver.TxID, message string) error {
	if v.SetDiscardedFn == nil {
		return nil
	}
	return v.SetDiscardedFn(ctx, txID, message)
}

func (v *Vault) DiscardTx(ctx context.Context, txID driver.TxID, message string) error {
	if v.DiscardTxFn == nil {
		return nil
	}
	return v.DiscardTxFn(ctx, txID, message)
}

func (v *Vault) CommitTX(ctx context.Context, txID driver.TxID, block driver.BlockNum, index driver.TxNum) error {
	if v.CommitTxFn == nil {
		return nil
	}
	return v.CommitTxFn(ctx, txID, block, index)
}

func (v *Vault) NewRWSet(ctx context.Context, txID driver.TxID) (driver.RWSet, error) {
	if v.NewRWSetFn == nil {
		return &RWSet{}, nil
	}
	return v.NewRWSetFn(ctx, txID)
}

func (v *Vault) RWSExists(ctx context.Context, id driver.TxID) bool {
	if v.RWSExistsFn == nil {
		return false
	}
	return v.RWSExistsFn(ctx, id)
}

func (v *Vault) Match(ctx context.Context, id driver.TxID, results []byte) error {
	if v.MatchFn == nil {
		return nil
	}
	return v.MatchFn(ctx, id, results)
}

type EnvelopeService struct {
	driver.EnvelopeService
	ExistsFn        func(context.Context, string) bool
	StoreEnvelopeFn func(context.Context, string, []byte) error
	LoadEnvelopeFn  func(context.Context, string) ([]byte, error)
}

func (s *EnvelopeService) Exists(ctx context.Context, txid string) (bool, error) {
	if s.ExistsFn == nil {
		return false, nil
	}
	return s.ExistsFn(ctx, txid), nil
}

func (s *EnvelopeService) StoreEnvelope(ctx context.Context, txid string, env []byte) error {
	if s.StoreEnvelopeFn == nil {
		return nil
	}
	return s.StoreEnvelopeFn(ctx, txid, env)
}

func (s *EnvelopeService) LoadEnvelope(ctx context.Context, txid string) ([]byte, error) {
	if s.LoadEnvelopeFn == nil {
		return nil, nil
	}
	return s.LoadEnvelopeFn(ctx, txid)
}

type RWSet struct {
	driver.RWSet
	NamespacesList []vstore.Namespace
	ReadKeys       map[vstore.Namespace][]string
	DoneCount      int
	SetStateFn     func(vstore.Namespace, vstore.PKey, vstore.RawValue) error
}

func (r *RWSet) Namespaces() []vstore.Namespace {
	return r.NamespacesList
}

func (r *RWSet) NumReads(ns vstore.Namespace) int {
	return len(r.ReadKeys[ns])
}

func (r *RWSet) GetReadKeyAt(ns vstore.Namespace, i int) (vstore.PKey, error) {
	keys := r.ReadKeys[ns]
	if i < 0 || i >= len(keys) {
		return "", errors.New("read index out of range")
	}
	return keys[i], nil
}

func (r *RWSet) Done() {
	r.DoneCount++
}

func (r *RWSet) SetState(_ context.Context, namespace vstore.Namespace, key vstore.PKey, value vstore.RawValue) error {
	if r.SetStateFn == nil {
		return nil
	}
	return r.SetStateFn(namespace, key, value)
}

type RWSetLoader struct {
	driver.RWSetLoader
	GetFromEnvelopeFn func(context.Context, driver.TxID) (driver.RWSet, driver.ProcessTransaction, error)
	GetFromETxFn      func(context.Context, driver.TxID) (driver.RWSet, driver.ProcessTransaction, error)
	InspectFromEnvFn  func(context.Context, driver.TxID, []byte) (driver.RWSet, driver.ProcessTransaction, error)
}

func (l *RWSetLoader) GetRWSetFromEnv(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	if l.GetFromEnvelopeFn == nil {
		return &RWSet{}, nil, nil
	}
	return l.GetFromEnvelopeFn(ctx, txID)
}

func (l *RWSetLoader) GetRWSetFromETx(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	if l.GetFromETxFn == nil {
		return &RWSet{}, nil, nil
	}
	return l.GetFromETxFn(ctx, txID)
}

func (l *RWSetLoader) GetInspectingRWSetFromEnv(ctx context.Context, id driver.TxID, envelopeRaw []byte) (driver.RWSet, driver.ProcessTransaction, error) {
	if l.InspectFromEnvFn == nil {
		return &RWSet{}, nil, nil
	}
	return l.InspectFromEnvFn(ctx, id, envelopeRaw)
}

type ProcessorManager struct {
	driver.ProcessorManager
	ProcessByIDFn func(context.Context, string, driver.TxID) error
}

func (m *ProcessorManager) ProcessByID(ctx context.Context, channel string, txid driver.TxID) error {
	if m.ProcessByIDFn == nil {
		return nil
	}
	return m.ProcessByIDFn(ctx, channel, txid)
}

type ProcessedTransaction struct {
	driver.ProcessedTransaction
	Valid               bool
	ValidationCodeValue int32
	EnvelopeBytes       []byte
	ResultsBytes        []byte
}

func (pt *ProcessedTransaction) IsValid() bool {
	return pt.Valid
}

func (pt *ProcessedTransaction) ValidationCode() int32 {
	return pt.ValidationCodeValue
}

func (pt *ProcessedTransaction) Envelope() []byte {
	return pt.EnvelopeBytes
}

func (pt *ProcessedTransaction) Results() []byte {
	return pt.ResultsBytes
}

type Ledger struct {
	driver.Ledger
	GetByIDFn func(context.Context, string) (driver.ProcessedTransaction, error)
}

func (l *Ledger) GetTransactionByID(ctx context.Context, txID string) (driver.ProcessedTransaction, error) {
	if l.GetByIDFn == nil {
		return nil, errors.New("missing test GetTransactionByID implementation")
	}
	return l.GetByIDFn(ctx, txID)
}

type FabricFinality struct {
	Err error
	// IsFinalFn, if set, answers IsFinal instead of Err.
	IsFinalFn func(ctx context.Context, txID string) error
}

func (f *FabricFinality) IsFinal(ctx context.Context, txID string) error {
	if f.IsFinalFn != nil {
		return f.IsFinalFn(ctx, txID)
	}
	return f.Err
}

type TransactionManager struct {
	driver.TransactionManager
	NewProcessedFromPayloadFn func([]byte) (driver.ProcessedTransaction, int32, error)
}

func (m *TransactionManager) NewProcessedTransactionFromEnvelopePayload(envelopePayload []byte) (driver.ProcessedTransaction, int32, error) {
	if m.NewProcessedFromPayloadFn == nil {
		return nil, -1, nil
	}
	return m.NewProcessedFromPayloadFn(envelopePayload)
}

type Counter struct{}

func (c *Counter) With(...string) metrics.Counter {
	return c
}

func (*Counter) Add(float64) {}

type Gauge struct{}

func (g *Gauge) With(...string) metrics.Gauge {
	return g
}

func (*Gauge) Add(float64) {}

func (*Gauge) Set(float64) {}

type Histogram struct{}

func (h *Histogram) With(...string) metrics.Histogram {
	return h
}

func (*Histogram) Observe(float64) {}

type MetricsProvider struct{}

func (*MetricsProvider) NewCounter(metrics.CounterOpts) metrics.Counter {
	return &Counter{}
}

func (*MetricsProvider) NewGauge(metrics.GaugeOpts) metrics.Gauge {
	return &Gauge{}
}

func (*MetricsProvider) NewHistogram(metrics.HistogramOpts) metrics.Histogram {
	return &Histogram{}
}

type FinalityListener struct{}

func (*FinalityListener) OnStatus(context.Context, driver.TxID, driver.ValidationCode, string) {
}

type QueryExecutor struct {
	driver.QueryExecutor
	DoneErr         error
	GetStateFn      func(context.Context, vstore.Namespace, vstore.PKey) (*driver.VaultRead, error)
	GetStateMDFn    func(context.Context, vstore.Namespace, vstore.PKey) (vstore.Metadata, driver.RawVersion, error)
	GetStateRangeFn func(context.Context, vstore.Namespace, vstore.PKey, vstore.PKey) (driver.VersionedResultsIterator, error)
}

func (q *QueryExecutor) GetState(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (*driver.VaultRead, error) {
	if q.GetStateFn == nil {
		return nil, nil
	}
	return q.GetStateFn(ctx, namespace, key)
}

func (q *QueryExecutor) GetStateMetadata(ctx context.Context, namespace vstore.Namespace, key vstore.PKey) (vstore.Metadata, driver.RawVersion, error) {
	if q.GetStateMDFn == nil {
		return nil, nil, nil
	}
	return q.GetStateMDFn(ctx, namespace, key)
}

func (q *QueryExecutor) GetStateRange(ctx context.Context, namespace vstore.Namespace, r vstore.KeyRange) (driver.VersionedResultsIterator, error) {
	if q.GetStateRangeFn == nil {
		return nil, nil
	}
	return q.GetStateRangeFn(ctx, namespace, r.Start, r.End)
}

func (q *QueryExecutor) Done() error {
	return q.DoneErr
}

type MembershipService struct {
	membership.MembershipService
	OrdererConfigFn  func(config.Network) (string, []*grpcconn.ConnectionConfig, error)
	UpdateFn         func(*cb.Envelope) error
	ConfigSequenceFn func() (uint64, error)
}

// ConfigSequence reports fdriver.ErrNotInitialized unless ConfigSequenceFn is set.
func (m *MembershipService) ConfigSequence() (uint64, error) {
	if m.ConfigSequenceFn == nil {
		return 0, driver.ErrNotInitialized
	}
	return m.ConfigSequenceFn()
}

func (m *MembershipService) OrdererConfig(cs config.Network) (string, []*grpcconn.ConnectionConfig, error) {
	if m.OrdererConfigFn == nil {
		return "", nil, nil
	}
	return m.OrdererConfigFn(cs)
}

func (m *MembershipService) Update(env *cb.Envelope) error {
	if m.UpdateFn == nil {
		return nil
	}
	return m.UpdateFn(env)
}

type OrderingService struct {
	ConsensusType string
	Endpoints     []*grpcconn.ConnectionConfig
	Err           error
	ConfigureFn   func(string, []*grpcconn.ConnectionConfig) error
}

func (s *OrderingService) Configure(consensusType string, orderers []*grpcconn.ConnectionConfig) error {
	s.ConsensusType = consensusType
	s.Endpoints = orderers
	if s.ConfigureFn != nil {
		return s.ConfigureFn(consensusType, orderers)
	}
	return s.Err
}

type VaultWithQueryErr struct {
	Vault
	Err error
}

func (v *VaultWithQueryErr) NewQueryExecutor(context.Context) (driver.QueryExecutor, error) {
	return nil, v.Err
}

type VaultWithQuery struct {
	Vault
	QE driver.QueryExecutor
}

func (v *VaultWithQuery) NewQueryExecutor(context.Context) (driver.QueryExecutor, error) {
	return v.QE, nil
}
