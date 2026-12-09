/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type VerifierProvider = driver.VerifierProvider

type TransactionType = driver.TransactionType

const (
	EndorserTransaction = driver.EndorserTransaction
)

type TransactionOptions struct {
	Creator         view.Identity
	Nonce           []byte
	TxID            string
	Channel         string
	RawRequest      []byte
	TransactionType TransactionType
}

type TransactionOption func(*TransactionOptions) error

func CompileTransactionOptions(opts ...TransactionOption) (*TransactionOptions, error) {
	txOptions := &TransactionOptions{
		TransactionType: EndorserTransaction,
	}
	for _, opt := range opts {
		if err := opt(txOptions); err != nil {
			return nil, err
		}
	}
	return txOptions, nil
}

func WithCreator(creator view.Identity) TransactionOption {
	return func(o *TransactionOptions) error {
		o.Creator = creator
		return nil
	}
}

func WithChannel(channel string) TransactionOption {
	return func(o *TransactionOptions) error {
		o.Channel = channel
		return nil
	}
}

func WithNonce(nonce []byte) TransactionOption {
	return func(o *TransactionOptions) error {
		o.Nonce = nonce
		return nil
	}
}

func WithTxID(txid string) TransactionOption {
	return func(o *TransactionOptions) error {
		o.TxID = txid
		return nil
	}
}

func WithRawRequest(rawRequest []byte) TransactionOption {
	return func(o *TransactionOptions) error {
		o.RawRequest = rawRequest
		return nil
	}
}

func WithTransactionType(tt TransactionType) TransactionOption {
	return func(o *TransactionOptions) error {
		o.TransactionType = tt
		return nil
	}
}

// TxID holds the inputs of a txID.
type TxID struct {
	Nonce   []byte
	Creator []byte
	// Channel is the channel of the transaction, the network's default channel if empty.
	// ComputeTxID uses it on platforms whose txID depends on the channel's MSPs, such as
	// Chaguar; a chaincode invocation ignores it.
	Channel string
}

func (t *TxID) String() string {
	return fmt.Sprintf("[%s:%s]", base64.StdEncoding.EncodeToString(t.Nonce), base64.StdEncoding.EncodeToString(t.Creator))
}

type ProposalResponse struct {
	pr driver.ProposalResponse
}

// NewProposalResponse returns a new instance of ProposalResponse for the passed arguments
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

func (r *ProposalResponse) VerifyEndorsement(provider VerifierProvider) error {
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

type Signer interface {
	Sign(message []byte) ([]byte, error)
}

type Transaction struct {
	fns *NetworkService
	tx  driver.Transaction
}

// NewTransaction returns a new instance of Transaction for the given arguments
func NewTransaction(fns *NetworkService, tx driver.Transaction) *Transaction {
	return &Transaction{fns: fns, tx: tx}
}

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

func (t *Transaction) Results() ([]byte, error) {
	return t.tx.Results()
}

func (t *Transaction) From(payload *Transaction) (err error) {
	return t.tx.From(payload.tx)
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

func (t *Transaction) SetProposal(chaincode, version, function string, params ...string) {
	t.tx.SetProposal(chaincode, version, function, params...)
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

func (t *Transaction) ResetTransient() {
	t.tx.ResetTransient()
}

func (t *Transaction) SetRWSet(ctx context.Context) error {
	return t.tx.SetRWSet(ctx)
}

func (t *Transaction) RWS() *RWSet {
	return NewRWSet(t.tx.RWS())
}

func (t *Transaction) Done() error {
	return t.tx.Done()
}

func (t *Transaction) Close() {
	t.tx.Close()
}

func (t *Transaction) Raw() ([]byte, error) {
	return t.tx.Raw()
}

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

func (t *Transaction) Endorse(ctx context.Context) error {
	return t.tx.Endorse(ctx)
}

func (t *Transaction) EndorseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.tx.EndorseWithIdentity(ctx, identity)
}

func (t *Transaction) EndorseWithSigner(ctx context.Context, identity view.Identity, s Signer) error {
	return t.tx.EndorseWithSigner(ctx, identity, s)
}

func (t *Transaction) EndorseProposal(ctx context.Context) error {
	return t.tx.EndorseProposal(ctx)
}

func (t *Transaction) EndorseProposalWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.tx.EndorseProposalWithIdentity(ctx, identity)
}

func (t *Transaction) EndorseProposalResponse(ctx context.Context) error {
	return t.tx.EndorseProposalResponse(ctx)
}

func (t *Transaction) EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error {
	return t.tx.EndorseProposalResponseWithIdentity(ctx, identity)
}

func (t *Transaction) AppendProposalResponse(response *ProposalResponse) error {
	return t.tx.AppendProposalResponse(response.pr)
}

func (t *Transaction) ProposalHasBeenEndorsedBy(party view.Identity) error {
	return t.tx.ProposalHasBeenEndorsedBy(party)
}

func (t *Transaction) StoreTransient(ctx context.Context) error {
	return t.tx.StoreTransient(ctx)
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

func (t *TransactionManager) NewTransaction(ctx context.Context, opts ...TransactionOption) (*Transaction, error) {
	options, err := CompileTransactionOptions(opts...)
	if err != nil {
		return nil, err
	}
	ch, err := t.fns.Channel(options.Channel)
	if err != nil {
		return nil, err
	}

	tx, err := t.fns.fns.TransactionManager().NewTransaction(ctx, options.TransactionType, options.Creator, options.Nonce, options.TxID, ch.Name(), options.RawRequest)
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
	options, err := CompileTransactionOptions(opts...)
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

func (t *TransactionManager) NewTransactionFromEnvelopeBytes(ctx context.Context, raw []byte, opts ...TransactionOption) (*Transaction, error) {
	options, err := CompileTransactionOptions(opts...)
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
func (t *TransactionManager) ComputeTxID(id *TxID) (string, error) {
	txID := &driver.TxIDComponents{Nonce: id.Nonce, Creator: id.Creator, Channel: id.Channel}
	res, err := t.fns.fns.TransactionManager().ComputeTxID(txID)
	id.Nonce = txID.Nonce
	id.Creator = txID.Creator
	return res, err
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

// EnvelopeService gives access to the transaction envelopes stored for a channel.
type EnvelopeService struct {
	ms driver.EnvelopeService
}

// Exists reports whether an envelope is stored for txid. It returns false when
// the store cannot be read; code that must tell a read failure from a missing
// envelope uses the channel's driver.EnvelopeService instead.
func (m *EnvelopeService) Exists(ctx context.Context, txid string) bool {
	ok, err := m.ms.Exists(ctx, txid)
	return ok && err == nil
}
