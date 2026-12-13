/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/txopts"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// TransactionOption sets an option of a transaction that TransactionManager creates or
// decodes. The With* functions build them.
type TransactionOption func(*transactionOptions) error

// transactionOptions holds the options a TransactionOption sets.
type transactionOptions txopts.Options

func init() {
	txopts.Compile = func(opts any) (*txopts.Options, error) {
		o, ok := opts.([]TransactionOption)
		if !ok {
			return nil, errors.Errorf("expected []fabric.TransactionOption, got %T", opts)
		}
		return compileOptions(o)
	}
}

// compileOptions applies opts in order to the options of an endorser transaction and
// returns the first error an option returns.
func compileOptions(opts []TransactionOption) (*txopts.Options, error) {
	to := &transactionOptions{TransactionType: driver.EndorserTransaction}
	for _, opt := range opts {
		if err := opt(to); err != nil {
			return nil, err
		}
	}
	return (*txopts.Options)(to), nil
}

// WithNetwork names the local network of the transaction; empty selects the default one.
// TransactionManager refuses a network other than its own.
func WithNetwork(network string) TransactionOption {
	return func(o *transactionOptions) error {
		o.Network = network
		return nil
	}
}

// WithCreator sets the identity that creates the transaction.
func WithCreator(creator view.Identity) TransactionOption {
	return func(o *transactionOptions) error {
		o.Creator = creator
		return nil
	}
}

func WithChannel(channel string) TransactionOption {
	return func(o *transactionOptions) error {
		o.Channel = channel
		return nil
	}
}

func WithNonce(nonce []byte) TransactionOption {
	return func(o *transactionOptions) error {
		o.Nonce = nonce
		return nil
	}
}

func WithTxID(txid string) TransactionOption {
	return func(o *transactionOptions) error {
		o.TxID = txid
		return nil
	}
}

func WithTransactionType(tt driver.TransactionType) TransactionOption {
	return func(o *transactionOptions) error {
		o.TransactionType = tt
		return nil
	}
}

type ProposalResponse struct {
	pr driver.ProposalResponse
}

// NewProposalResponse wraps pr, a proposal response of the driver, for SDKs and tests
// built on FSC.
func NewProposalResponse(pr driver.ProposalResponse) *ProposalResponse {
	return &ProposalResponse{pr: pr}
}

func (r *ProposalResponse) ResponseStatus() int32 {
	return r.pr.ResponseStatus()
}

func (r *ProposalResponse) ResponseMessage() string {
	return r.pr.ResponseMessage()
}

func (r *ProposalResponse) Endorser() []byte {
	return r.pr.Endorser()
}

func (r *ProposalResponse) Payload() []byte {
	return r.pr.Payload()
}

func (r *ProposalResponse) EndorserSignature() []byte {
	return r.pr.EndorserSignature()
}

func (r *ProposalResponse) Results() []byte {
	return r.pr.Results()
}

func (r *ProposalResponse) Bytes() ([]byte, error) {
	return r.pr.Bytes()
}

func (r *ProposalResponse) VerifyEndorsement(provider driver.VerifierProvider) error {
	return r.pr.VerifyEndorsement(provider)
}

type Proposal struct {
	p driver.Proposal
}

func (p *Proposal) Header() []byte {
	return p.p.Header()
}

func (p *Proposal) Payload() []byte {
	return p.p.Payload()
}

type SignedProposal struct {
	s driver.SignedProposal
}

// ProposalBytes returns the marshalled proposal, or nil when the transaction has
// no signed proposal.
func (p *SignedProposal) ProposalBytes() []byte {
	if p.s == nil {
		return nil
	}
	return p.s.ProposalBytes()
}

func (p *SignedProposal) Signature() []byte {
	return p.s.Signature()
}

func (p *SignedProposal) ProposalHash() []byte {
	return p.s.ProposalHash()
}

func (p *SignedProposal) ChaincodeName() string {
	return p.s.ChaincodeName()
}

func (p *SignedProposal) ChaincodeVersion() string {
	return p.s.ChaincodeVersion()
}

type Transaction struct {
	fns *NetworkService
	tx  driver.Transaction
}

// NewTransaction wraps tx, a transaction of the driver on the network fns, for SDKs and
// tests built on FSC.
func NewTransaction(fns *NetworkService, tx driver.Transaction) *Transaction {
	return &Transaction{fns: fns, tx: tx}
}

// Creator returns the identity that created the transaction.
func (t *Transaction) Creator() view.Identity {
	return t.tx.Creator()
}

func (t *Transaction) Nonce() []byte {
	return t.tx.Nonce()
}

func (t *Transaction) ID() string {
	return t.tx.ID()
}

func (t *Transaction) Network() string {
	return t.tx.Network()
}

func (t *Transaction) Channel() string {
	return t.tx.Channel()
}

// ChannelKey returns the key of the channel the transaction is bound to, the key
// its bytes carry for another node. It returns nil, and no error, for a driver
// transaction that has no channel key, and an error while the key of its channel
// cannot be read under ctx.
func (t *Transaction) ChannelKey(ctx context.Context) (*driver.ChannelKey, error) {
	keyed, ok := t.tx.(interface {
		ChannelKey(ctx context.Context) (*driver.ChannelKey, error)
	})
	if !ok {
		return nil, nil
	}
	return keyed.ChannelKey(ctx)
}

// Function returns the chaincode function the transaction invokes. It can be empty for
// a transaction read from an envelope, see driver.Transaction.Function.
func (t *Transaction) Function() string {
	return t.tx.Function()
}

// Parameters returns the arguments after the function. It can be empty, see Function.
func (t *Transaction) Parameters() [][]byte {
	return t.tx.Parameters()
}

// Chaincode returns the name of the chaincode the transaction invokes. It can be empty
// for a transaction read from an envelope, see driver.Transaction.Chaincode.
func (t *Transaction) Chaincode() string {
	return t.tx.Chaincode()
}

// ChaincodeVersion returns the chaincode version. It can be empty, see Chaincode.
func (t *Transaction) ChaincodeVersion() string {
	return t.tx.ChaincodeVersion()
}

func (t *Transaction) SetFromBytes(raw []byte) error {
	return t.tx.SetFromBytes(raw)
}

func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	return t.tx.SetFromEnvelopeBytes(raw)
}

func (t *Transaction) Proposal() *Proposal {
	return &Proposal{t.tx.Proposal()}
}

func (t *Transaction) SignedProposal() *SignedProposal {
	return &SignedProposal{s: t.tx.SignedProposal()}
}

// SetProposal sets the chaincode invocation the transaction proposes.
func (t *Transaction) SetProposal(p driver.ProposalSpec) {
	t.tx.SetProposal(p)
}

func (t *Transaction) AppendParameter(p []byte) {
	t.tx.AppendParameter(p)
}

func (t *Transaction) SetParameterAt(i int, p []byte) error {
	return t.tx.SetParameterAt(i, p)
}

func (t *Transaction) Transient() TransientMap {
	return TransientMap(t.tx.Transient())
}

func (t *Transaction) Close() {
	t.tx.Close()
}

// GetRWSet returns the read-write set of the transaction: the open one if there is
// one, otherwise the one of its proposal responses, the one it was serialized with,
// or a new one, in that order.
func (t *Transaction) GetRWSet(ctx context.Context) (*RWSet, error) {
	rws, err := t.tx.GetRWSet(ctx)
	if err != nil {
		return nil, err
	}
	return NewRWSet(rws), nil
}

func (t *Transaction) Bytes() ([]byte, error) {
	return t.tx.Bytes()
}

// Endorse is EndorseWithIdentity with the transaction's creator.
func (t *Transaction) Endorse(ctx context.Context) error {
	return t.tx.Endorse(ctx)
}

// EndorseWithIdentity signs the proposal with identity if the transaction has no
// signed proposal yet, adds identity's endorsement if the transaction has a read-write
// set, and stores the transient data. Endorsing releases the read-write set, as Close does.
func (t *Transaction) EndorseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.tx.EndorseWithIdentity(ctx, identity)
}

// EndorseProposal signs the transaction's proposal with its creator. It
// releases the read-write set, as Close does.
func (t *Transaction) EndorseProposal(ctx context.Context) error {
	return t.tx.EndorseProposal(ctx)
}

// EndorseProposalResponseWithIdentity adds identity's endorsement of the transaction's
// read-write set, then releases the read-write set as Close does. The transaction
// must have a signed proposal.
func (t *Transaction) EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.tx.EndorseProposalResponseWithIdentity(ctx, identity)
}

func (t *Transaction) AppendProposalResponse(response *ProposalResponse) error {
	return t.tx.AppendProposalResponse(response.pr)
}

func (t *Transaction) ProposalResponses() ([]*ProposalResponse, error) {
	var res []*ProposalResponse
	responses, err := t.tx.ProposalResponses()
	if err != nil {
		return nil, errors.WithMessage(err, "failed to fetch proposal responses")
	}
	for _, resp := range responses {
		res = append(res, &ProposalResponse{pr: resp})
	}
	return res, nil
}

func (t *Transaction) ProposalResponse() ([]byte, error) {
	return t.tx.ProposalResponse()
}

func (t *Transaction) BytesNoTransient() ([]byte, error) {
	return t.tx.BytesNoTransient()
}

func (t *Transaction) FabricNetworkService() *NetworkService {
	return t.fns
}

func (t *Transaction) Envelope() (*Envelope, error) {
	env, err := t.tx.Envelope()
	if err != nil {
		return nil, err
	}
	return NewEnvelope(env), nil
}

type TransactionManager struct {
	fns *NetworkService
}

func (t *TransactionManager) NewEnvelope() *Envelope {
	return NewEnvelope(t.fns.fns.TransactionManager().NewEnvelope())
}

func (t *TransactionManager) NewProposalResponseFromBytes(raw []byte) (*ProposalResponse, error) {
	pr, err := t.fns.fns.TransactionManager().NewProposalResponseFromBytes(raw)
	if err != nil {
		return nil, err
	}
	return &ProposalResponse{pr: pr}, nil
}

// compile compiles opts and refuses a network other than the one of t.
func (t *TransactionManager) compile(opts []TransactionOption) (*txopts.Options, error) {
	options, err := compileOptions(opts)
	if err != nil {
		return nil, err
	}
	if options.Network != "" && options.Network != t.fns.Name() {
		return nil, errors.Errorf("transaction option names network [%s], not [%s]", options.Network, t.fns.Name())
	}
	return options, nil
}

// NewTransaction creates a transaction on the channel opts name, the default channel
// if they name none. It fails if opts name a network other than this one.
func (t *TransactionManager) NewTransaction(ctx context.Context, opts ...TransactionOption) (*Transaction, error) {
	options, err := t.compile(opts)
	if err != nil {
		return nil, err
	}
	ch, err := t.fns.Channel(options.Channel)
	if err != nil {
		return nil, err
	}

	tx, err := t.fns.fns.TransactionManager().NewTransaction(ctx, driver.TransactionSpec{
		TransactionType: options.TransactionType,
		Creator:         options.Creator,
		Nonce:           options.Nonce,
		TxID:            options.TxID,
		Channel:         ch.Name(),
	})
	if err != nil {
		return nil, err
	}

	return &Transaction{
		fns: t.fns,
		tx:  tx,
	}, nil
}

// NewTransactionFromBytes decodes a transaction from its serialized form. It
// does not validate data received from a peer; use endorser.ValidateReceived.
func (t *TransactionManager) NewTransactionFromBytes(ctx context.Context, raw []byte, opts ...TransactionOption) (*Transaction, error) {
	options, err := t.compile(opts)
	if err != nil {
		return nil, err
	}
	ch, err := t.fns.Channel(options.Channel)
	if err != nil {
		return nil, err
	}

	tx, err := t.fns.fns.TransactionManager().NewTransactionFromBytes(ctx, ch.Name(), raw)
	if err != nil {
		return nil, err
	}

	return &Transaction{
		fns: t.fns,
		tx:  tx,
	}, nil
}

// NewTransactionFromEnvelopeBytes decodes the transaction in raw, a serialized
// envelope, on the channel opts name. It does not validate data received from a peer.
func (t *TransactionManager) NewTransactionFromEnvelopeBytes(ctx context.Context, raw []byte, opts ...TransactionOption) (*Transaction, error) {
	options, err := t.compile(opts)
	if err != nil {
		return nil, err
	}
	ch, err := t.fns.Channel(options.Channel)
	if err != nil {
		return nil, err
	}

	tx, err := t.fns.fns.TransactionManager().NewTransactionFromEnvelopeBytes(ctx, ch.Name(), raw)
	if err != nil {
		return nil, err
	}

	return &Transaction{
		fns: t.fns,
		tx:  tx,
	}, nil
}

// ComputeTxID returns the txID of a transaction with id's nonce and creator, as the network's
// platform derives it, and sets an empty id.Nonce to the random nonce it used. On Fabric it
// never fails; on Chaguar it fails if id.Channel's membership cannot tell whether the
// creator's MSP is Idemix, for example while the channel has no configuration in force.
func (t *TransactionManager) ComputeTxID(id *driver.TxIDComponents) (string, error) {
	return t.fns.fns.TransactionManager().ComputeTxID(id)
}

type MetadataService struct {
	ms driver.MetadataService
}

func (m *MetadataService) Exists(ctx context.Context, txid string) bool {
	return m.ms.Exists(ctx, txid)
}

func (m *MetadataService) StoreTransient(ctx context.Context, txid string, transientMap TransientMap) error {
	return m.ms.StoreTransient(ctx, txid, driver.TransientMap(transientMap))
}

func (m *MetadataService) LoadTransient(ctx context.Context, txid string) (TransientMap, error) {
	res, err := m.ms.LoadTransient(ctx, txid)
	if err != nil {
		return nil, err
	}
	return TransientMap(res), nil
}
