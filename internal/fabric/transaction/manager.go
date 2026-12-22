/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fabricpb"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/nonce"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	vdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

type ChannelProvider interface {
	Channel(name string) (driver.Channel, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../mock/transaction_factory.go -fake-name TransactionFactory . Factory

// Factory creates the transactions of one [driver.TransactionType] for a
// transaction manager.
type Factory interface {
	// NewTransaction creates a transaction on spec.Channel. It ignores
	// spec.TransactionType, which the manager picks the factory by.
	NewTransaction(ctx context.Context, spec driver.TransactionSpec) (driver.Transaction, error)
}

type Manager struct {
	factories map[driver.TransactionType]Factory
}

func NewManager() *Manager {
	return &Manager{factories: map[driver.TransactionType]Factory{}}
}

// ComputeTxID returns ComputeTxID(id). It never fails.
func (*Manager) ComputeTxID(id *driver.TxIDComponents) (string, error) {
	return ComputeTxID(id), nil
}

func (*Manager) NewEnvelope() driver.Envelope {
	return NewEnvelope()
}

func (*Manager) NewProposalResponseFromBytes(raw []byte) (driver.ProposalResponse, error) {
	return NewProposalResponseFromBytes(raw)
}

func (m *Manager) NewTransaction(ctx context.Context, spec driver.TransactionSpec) (driver.Transaction, error) {
	factory, ok := m.factories[spec.TransactionType]
	if !ok {
		return nil, errors.Errorf("transaction type [%d] not recognized", spec.TransactionType)
	}
	tx, err := factory.NewTransaction(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &WrappedTransaction{Transaction: tx, TransactionType: spec.TransactionType}, nil
}

// NewTransactionFromBytes decodes a transaction serialized by WrappedTransaction.Bytes
// on this network, bound to the channel the transaction names. It does not check
// that the bytes were built on this network; a caller decoding bytes received from
// another node picks the network by SerializedTransaction.Key first. raw is the JSON of a
// SerializedTransaction or a Fabric TransactionEnvelope (see fabricpb.JSONFor); an envelope of
// another platform is an error.
func (m *Manager) NewTransactionFromBytes(ctx context.Context, channel string, raw []byte) (driver.Transaction, error) {
	raw, err := fabricpb.JSONFor(raw, fabricpb.Platform)
	if err != nil {
		return nil, err
	}
	txRaw := &SerializedTransaction{}
	if err := json.Unmarshal(raw, txRaw); err != nil {
		return nil, err
	}
	factory, ok := m.factories[txRaw.Type]
	if !ok {
		return nil, errors.Errorf("transaction type [%d] not recognized", txRaw.Type)
	}
	tx, err := factory.NewTransaction(ctx, driver.TransactionSpec{Channel: channel})
	if err != nil {
		return nil, err
	}
	if err := tx.SetFromBytes(txRaw.Raw); err != nil {
		return nil, err
	}
	return &WrappedTransaction{Transaction: tx, TransactionType: txRaw.Type}, nil
}

func (m *Manager) NewTransactionFromEnvelopeBytes(ctx context.Context, channel string, raw []byte) (driver.Transaction, error) {
	cht, err := GetChannelHeaderType(raw)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to extract channel header type")
	}

	factory, ok := m.factories[driver.TransactionType(cht)]
	if !ok {
		return nil, errors.Errorf("transaction type [%d] not recognized", cht)
	}
	tx, err := factory.NewTransaction(ctx, driver.TransactionSpec{Channel: channel})
	if err != nil {
		return nil, err
	}
	err = tx.SetFromEnvelopeBytes(raw)
	if err != nil {
		return nil, err
	}
	return &WrappedTransaction{Transaction: tx, TransactionType: driver.TransactionType(cht)}, nil
}

func (m *Manager) AddTransactionFactory(tt driver.TransactionType, factory Factory) {
	m.factories[tt] = factory
}

func (*Manager) NewProcessedTransactionFromEnvelopePayload(envelopePayload []byte) (driver.ProcessedTransaction, int32, error) {
	return NewProcessedTransactionFromEnvelopePayload(envelopePayload)
}

func (*Manager) NewProcessedTransactionFromEnvelopeRaw(envelope []byte) (driver.ProcessedTransaction, error) {
	return NewProcessedTransactionFromEnvelopeRaw(envelope)
}

func (*Manager) NewProcessedTransaction(pt []byte) (driver.ProcessedTransaction, error) {
	return NewProcessedTransaction(pt)
}

type EndorserTransactionFactory struct {
	networkName     string
	channelProvider ChannelProvider
	sigService      vdriver.SigService
}

func NewEndorserTransactionFactory(networkName string, channelProvider ChannelProvider, sigService vdriver.SigService) *EndorserTransactionFactory {
	return &EndorserTransactionFactory{networkName: networkName, channelProvider: channelProvider, sigService: sigService}
}

func (e *EndorserTransactionFactory) NewTransaction(_ context.Context, spec driver.TransactionSpec) (driver.Transaction, error) {
	ch, err := e.channelProvider.Channel(spec.Channel)
	if err != nil {
		return nil, err
	}

	txNonce, creator, txid, channel := spec.Nonce, spec.Creator, spec.TxID, spec.Channel

	if len(txNonce) == 0 {
		txNonce, err = nonce.Random()
		if err != nil {
			return nil, err
		}
	}
	if len(txid) == 0 {
		txid = protoutil.ComputeTxID(txNonce, creator)
	}

	return &Transaction{
		channelProvider: e.channelProvider,
		sigService:      e.sigService,
		channel:         ch,
		TCreator:        creator,
		TNonce:          txNonce,
		TTxID:           txid,
		TNetwork:        e.networkName,
		TChannel:        channel,
		TTransient:      map[string][]byte{},
	}, nil
}

// WrappedTransaction is a driver.Transaction that serializes together with its
// transaction type and the ChannelKey of its channel, so that a receiving node can
// pick both the local network and the transaction factory.
type WrappedTransaction struct {
	driver.Transaction
	TransactionType driver.TransactionType
}

// ChannelKey forwards to the wrapped transaction when it exposes one, and returns
// nil, nil otherwise.
func (w *WrappedTransaction) ChannelKey(ctx context.Context) (*driver.ChannelKey, error) {
	keyed, ok := w.Transaction.(interface {
		ChannelKey(ctx context.Context) (*driver.ChannelKey, error)
	})
	if !ok {
		return nil, nil
	}
	return keyed.ChannelKey(ctx)
}

func (w *WrappedTransaction) Bytes() ([]byte, error) {
	raw, err := w.Transaction.Bytes()
	if err != nil {
		return nil, err
	}
	return w.wrap(raw)
}

func (w *WrappedTransaction) BytesNoTransient() ([]byte, error) {
	raw, err := w.Transaction.BytesNoTransient()
	if err != nil {
		return nil, err
	}
	return w.wrap(raw)
}

func (w *WrappedTransaction) wrap(raw []byte) ([]byte, error) {
	return json.Marshal(&SerializedTransaction{Type: w.TransactionType, Raw: raw, Key: ChannelKeyOf(w.Transaction)})
}

// channelKeyOfTimeout bounds how long ChannelKeyOf waits for the key of a channel
// whose block 0 has not been read yet.
const channelKeyOfTimeout = 10 * time.Second

// ChannelKeyOf returns the ChannelKey of the channel tx is bound to, or nil if tx
// exposes none or its key cannot be read within channelKeyOfTimeout. Serialization
// does not fail for a missing key: the bytes are also stored and hashed locally, and
// a receiver treats bytes without a key as coming from a node that does not send one.
func ChannelKeyOf(tx driver.Transaction) *driver.ChannelKey {
	keyed, ok := tx.(interface {
		ChannelKey(ctx context.Context) (*driver.ChannelKey, error)
	})
	if !ok {
		return nil
	}
	// Serialization (Bytes, MarshalJSON) takes no context, so the read gets a bound of its own.
	ctx, cancel := context.WithTimeout(context.Background(), channelKeyOfTimeout) //nolint:forbidigo // see above
	defer cancel()
	key, err := keyed.ChannelKey(ctx)
	if err != nil {
		logger.Warnf("tx [%s]: serializing without a channel key: %v", tx.ID(), err)
		return nil
	}
	return key
}

// SerializedTransaction is the encoding of a Fabric transaction sent to another node.
type SerializedTransaction struct {
	Type driver.TransactionType
	Raw  []byte
	// Key identifies the channel of the transaction to the receiving node. It is
	// nil in the bytes of a node that does not send it.
	Key *driver.ChannelKey `json:",omitempty"`
}
