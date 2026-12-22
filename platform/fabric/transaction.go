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

// WithChannel names the channel of the transaction; empty selects the network's default
// channel.
func WithChannel(channel string) TransactionOption {
	return func(o *transactionOptions) error {
		o.Channel = channel
		return nil
	}
}

// WithNonce sets the transaction nonce; empty draws a random one.
func WithNonce(nonce []byte) TransactionOption {
	return func(o *transactionOptions) error {
		o.Nonce = nonce
		return nil
	}
}

// WithTxID sets the transaction ID; empty lets the driver compute it from the nonce and
// the creator. On a Chaguar network the ID stays empty when no creator is set.
func WithTxID(txid string) TransactionOption {
	return func(o *transactionOptions) error {
		o.TxID = txid
		return nil
	}
}

// WithTransactionType sets the type of the transaction. The default is
// [driver.EndorserTransaction].
func WithTransactionType(tt driver.TransactionType) TransactionOption {
	return func(o *transactionOptions) error {
		o.TransactionType = tt
		return nil
	}
}

// ProposalResponse is an endorser's response to a transaction proposal.
type ProposalResponse struct {
	pr driver.ProposalResponse
}

// NewProposalResponse wraps pr, a proposal response of the driver, for SDKs and tests
// built on FSC.
func NewProposalResponse(pr driver.ProposalResponse) *ProposalResponse {
	return &ProposalResponse{pr: pr}
}

// ResponseStatus returns the status of the endorser's response.
func (r *ProposalResponse) ResponseStatus() int32 {
	return r.pr.ResponseStatus()
}

// ResponseMessage returns the message of the endorser's response.
func (r *ProposalResponse) ResponseMessage() string {
	return r.pr.ResponseMessage()
}

// Endorser returns the serialized identity of the endorser.
func (r *ProposalResponse) Endorser() []byte {
	return r.pr.Endorser()
}

// Payload returns the payload the endorsement covers.
func (r *ProposalResponse) Payload() []byte {
	return r.pr.Payload()
}

// EndorserSignature returns the endorser's signature material, as
// [driver.ProposalResponse.EndorserSignature] describes: on Chaguar it is the
// serialized per-namespace endorsements.
func (r *ProposalResponse) EndorserSignature() []byte {
	return r.pr.EndorserSignature()
}

// Results returns the serialized read-write set the endorser produced.
func (r *ProposalResponse) Results() []byte {
	return r.pr.Results()
}

// Bytes returns the serialized proposal response, which
// [TransactionManager.NewProposalResponseFromBytes] reads.
func (r *ProposalResponse) Bytes() ([]byte, error) {
	return r.pr.Bytes()
}

// VerifyEndorsement returns nil if the driver accepts the endorsement, with the
// signatures checked by the verifier that provider returns for the endorser, and an
// error otherwise; see [driver.ProposalResponse.VerifyEndorsement] for what Chaguar also
// requires. It does not check which transaction the response endorses.
func (r *ProposalResponse) VerifyEndorsement(provider driver.VerifierProvider) error {
	return r.pr.VerifyEndorsement(provider)
}

// Endorses reports whether r endorses tx. On Fabric it checks that r's proposal hash
// matches tx's signed proposal; on Chaguar it checks that r's Response.Payload matches
// tx's ID. It returns nil if the driver's proposal response does not implement the check.
func (r *ProposalResponse) Endorses(tx *Transaction) error {
	checker, ok := r.pr.(interface {
		Endorses(driver.Transaction) error
	})
	if !ok || tx == nil {
		return nil
	}
	return checker.Endorses(tx.tx)
}

// Proposal is the proposal of a [Transaction].
type Proposal struct {
	p driver.Proposal
}

// Header returns the serialized header of the proposal.
func (p *Proposal) Header() []byte {
	return p.p.Header()
}

// Payload returns the serialized payload of the proposal.
func (p *Proposal) Payload() []byte {
	return p.p.Payload()
}

// SignedProposal is the signed proposal of a [Transaction]. While the transaction has
// no signed proposal, ProposalBytes returns nil and the other methods must not be called.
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

// Signature returns the signature over the proposal bytes.
func (p *SignedProposal) Signature() []byte {
	return p.s.Signature()
}

// ProposalHash returns the Fabric proposal hash, which covers the proposal without its
// transient data. Fabric endorsements carry it in their payload; Chaguar endorsements do
// not.
func (p *SignedProposal) ProposalHash() []byte {
	return p.s.ProposalHash()
}

// ChaincodeName returns the name of the chaincode the proposal invokes.
func (p *SignedProposal) ChaincodeName() string {
	return p.s.ChaincodeName()
}

// ChaincodeVersion returns the chaincode version the proposal names, possibly empty.
func (p *SignedProposal) ChaincodeVersion() string {
	return p.s.ChaincodeVersion()
}

// Transaction is a transaction of a network: its proposal, read-write set, transient data
// and endorsements. [TransactionManager] creates and decodes it.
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

// Nonce returns the transaction nonce.
func (t *Transaction) Nonce() []byte {
	return t.tx.Nonce()
}

// ID returns the transaction ID.
func (t *Transaction) ID() string {
	return t.tx.ID()
}

// Network returns the name of the network the transaction is bound to.
func (t *Transaction) Network() string {
	return t.tx.Network()
}

// Channel returns the name of the transaction's channel.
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

// SetFromBytes sets the transaction to raw, as [driver.Transaction.SetFromBytes]
// describes. To read the output of [Transaction.Bytes], use
// [TransactionManager.NewTransactionFromBytes].
func (t *Transaction) SetFromBytes(raw []byte) error {
	return t.tx.SetFromBytes(raw)
}

// SetFromEnvelopeBytes sets the transaction to the one in raw, a serialized Fabric
// endorser-transaction envelope; on Chaguar this excludes the envelope
// [Transaction.Envelope] returns. It fails if the proposal hash in the endorsed payload differs from the envelope's proposal
// hash; it does not verify the endorsement signatures.
func (t *Transaction) SetFromEnvelopeBytes(raw []byte) error {
	return t.tx.SetFromEnvelopeBytes(raw)
}

// Proposal returns the transaction's proposal.
func (t *Transaction) Proposal() *Proposal {
	return &Proposal{t.tx.Proposal()}
}

// SignedProposal returns the transaction's signed proposal; see [SignedProposal] for a
// transaction that has none yet.
func (t *Transaction) SignedProposal() *SignedProposal {
	return &SignedProposal{s: t.tx.SignedProposal()}
}

// SetProposal sets the chaincode invocation the transaction proposes.
func (t *Transaction) SetProposal(p driver.ProposalSpec) {
	t.tx.SetProposal(p)
}

// AppendParameter appends p to the parameters of the transaction.
func (t *Transaction) AppendParameter(p []byte) {
	t.tx.AppendParameter(p)
}

// SetParameterAt replaces the i-th parameter with p. It fails if i is not less than
// the number of parameters.
func (t *Transaction) SetParameterAt(i int, p []byte) error {
	return t.tx.SetParameterAt(i, p)
}

// Transient returns the transient data of the transaction.
func (t *Transaction) Transient() TransientMap {
	return TransientMap(t.tx.Transient())
}

// Close releases the transaction's read-write set, if it has one.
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

// Bytes returns the serialized transaction, transient data included, which
// [TransactionManager.NewTransactionFromBytes] reads.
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

// AppendProposalResponse adds response unless the transaction already has one of the same
// endorser.
func (t *Transaction) AppendProposalResponse(response *ProposalResponse) error {
	return t.tx.AppendProposalResponse(response.pr)
}

// ProposalResponses returns the proposal responses of the transaction.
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

// ProposalResponse returns the serialized proposal response this transaction last
// produced by endorsing.
func (t *Transaction) ProposalResponse() ([]byte, error) {
	return t.tx.ProposalResponse()
}

// BytesNoTransient is [Transaction.Bytes] without the transient data.
func (t *Transaction) BytesNoTransient() ([]byte, error) {
	return t.tx.BytesNoTransient()
}

// FabricNetworkService returns the network service the transaction belongs to.
func (t *Transaction) FabricNetworkService() *NetworkService {
	return t.fns
}

// Envelope returns the envelope that submits the transaction with its endorsements.
func (t *Transaction) Envelope() (*Envelope, error) {
	env, err := t.tx.Envelope()
	if err != nil {
		return nil, err
	}
	return NewEnvelope(env), nil
}

// TransactionManager creates and decodes the transactions, envelopes and proposal
// responses of a network. Get it with [NetworkService.TransactionManager].
type TransactionManager struct {
	fns *NetworkService
}

// NewEnvelope returns an empty envelope, to fill with [driver.Envelope.FromBytes] or
// [Envelope.UnmarshalJSON].
func (t *TransactionManager) NewEnvelope() *Envelope {
	return NewEnvelope(t.fns.fns.TransactionManager().NewEnvelope())
}

// NewProposalResponseFromBytes decodes raw, a proposal response serialized by
// [ProposalResponse.Bytes].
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

// NewTransactionFromBytes decodes a transaction from its serialized form. The
// transaction is bound to the channel raw names; the channel opts name must exist
// on this network but does not pick the result's channel. It does not validate
// data received from a peer; use endorser.ValidateReceived.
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
// envelope, as [Transaction.SetFromEnvelopeBytes] does. The transaction is bound to
// the envelope's channel; the channel opts name must exist on this network but does
// not pick the result's channel. It does not validate data received from a peer.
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

// MetadataService stores the transient data of a channel's transactions. Get it with
// [Channel.MetadataService].
type MetadataService struct {
	ms driver.MetadataService
}

// Exists reports whether transient data is stored for txid. It also reports false when
// the store cannot be read.
func (m *MetadataService) Exists(ctx context.Context, txid string) bool {
	return m.ms.Exists(ctx, txid)
}

// StoreTransient stores transientMap as the transient data of txid. If txid
// already has transient data, it keeps the stored data and returns nil.
func (m *MetadataService) StoreTransient(ctx context.Context, txid string, transientMap TransientMap) error {
	return m.ms.StoreTransient(ctx, txid, driver.TransientMap(transientMap))
}

// LoadTransient returns the transient data stored for txid.
func (m *MetadataService) LoadTransient(ctx context.Context, txid string) (TransientMap, error) {
	res, err := m.ms.LoadTransient(ctx, txid)
	if err != nil {
		return nil, err
	}
	return TransientMap(res), nil
}
