/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// TransactionType identifies the kind of a transaction by the header type of its
// envelope.
type TransactionType int32

const (
	// EndorserTransaction is the type of an endorser transaction.
	EndorserTransaction = TransactionType(cb.HeaderType_ENDORSER_TRANSACTION)
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/envelope.go -fake-name Envelope . Envelope

// Envelope is a transaction envelope.
//
// Implemented by FSC only; methods may be added in minor releases.
type Envelope interface {
	// TxID returns the ID of the envelope's transaction.
	TxID() string
	// Bytes returns the serialized envelope.
	Bytes() ([]byte, error)
	// FromBytes sets the envelope to the serialized envelope raw.
	FromBytes(raw []byte) error
	// String returns a human-readable form of the envelope.
	String() string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/proposal_response.go -fake-name ProposalResponse . ProposalResponse

// ProposalResponse is an endorser's response to a proposal.
//
// Implemented by FSC only; methods may be added in minor releases.
type ProposalResponse interface {
	// Endorser returns the serialized identity of the endorser.
	Endorser() []byte
	// Payload returns the payload the endorsement covers.
	Payload() []byte
	// EndorserSignature returns the endorser's signature material. On Fabric it
	// is the signature over Payload and Endorser; on Chaguar it is the serialized
	// per-namespace endorsements.
	EndorserSignature() []byte
	// Results returns the serialized read-write set the endorser produced.
	Results() []byte
	// ResponseStatus returns the status of the endorser's response.
	ResponseStatus() int32
	// ResponseMessage returns the message of the endorser's response.
	ResponseMessage() string
	// Bytes returns the serialized proposal response.
	Bytes() ([]byte, error)
	// VerifyEndorsement returns nil if the driver accepts the endorsement, with
	// the signatures checked by the verifier provider gives for the endorser, and
	// an error otherwise. A driver may reject a response whose signatures verify:
	// Chaguar also requires an X.509 endorser, at least one namespace and exactly
	// one endorsement per namespace, each naming the endorser's MSP. It does not
	// check which transaction the response endorses.
	VerifyEndorsement(provider VerifierProvider) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/proposal.go -fake-name Proposal . Proposal

// Proposal is a transaction proposal.
//
// Implemented by FSC only; methods may be added in minor releases.
type Proposal interface {
	// Header returns the serialized header of the proposal.
	Header() []byte
	// Payload returns the serialized payload of the proposal.
	Payload() []byte
}

// TransientMap is the transient data of a transaction, keyed by name. It travels
// with the transaction but is not part of what is committed.
type TransientMap map[string][]byte

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/metadata_service.go -fake-name MetadataService . MetadataService

// MetadataService stores the transient data and field mappings of
// transactions.
//
// Implemented by FSC only; methods may be added in minor releases.
type MetadataService interface {
	// Exists reports whether transient data is stored for txid. It also reports
	// false when the store cannot be read.
	Exists(ctx context.Context, txid string) bool
	// StoreTransient stores transientMap as the transient data of txid. If txid
	// already has transient data, it keeps the stored data and returns nil.
	StoreTransient(ctx context.Context, txid string, transientMap TransientMap) error
	// LoadTransient returns the transient data stored for txid.
	LoadTransient(ctx context.Context, txid string) (TransientMap, error)
	// PutFieldMapping persists a hash-hiding field-mapping preimage keyed by
	// (ns, key, valueDigest), where valueDigest = sha256(committed on-ledger value).
	// Keying by the digest keeps overwrites/deletes unambiguous: a reader resolves
	// the exact preimage for the value it actually observes on the ledger. If
	// (ns, key, valueDigest) already has a mapping, it keeps the stored one and
	// returns nil.
	PutFieldMapping(ctx context.Context, ns, key string, valueDigest []byte, mapping TransientMap) error
	// GetFieldMapping returns the field-mapping previously persisted for
	// (ns, key, valueDigest). A missing mapping may be reported as an error, so
	// callers should treat an error as "no mapping" rather than a hard failure.
	GetFieldMapping(ctx context.Context, ns, key string, valueDigest []byte) (TransientMap, error)
}

// EnvelopeService stores the envelopes of a channel's transactions, keyed by
// transaction ID.
//
// Implemented by FSC only; methods may be added in minor releases.
type EnvelopeService interface {
	// Exists reports whether an envelope is stored for txid. An error means the
	// store could not be read, so the answer is unknown: callers must not treat
	// it as a missing envelope.
	Exists(ctx context.Context, txid string) (bool, error)
	// StoreEnvelope stores env, a serialized envelope, under txid. If txid
	// already has an envelope, it keeps the stored one and returns nil for the
	// same bytes and an error wrapping the storage driver's ErrConflict for
	// different ones.
	StoreEnvelope(ctx context.Context, txid string, env []byte) error
	// LoadEnvelope returns the envelope stored under txid.
	LoadEnvelope(ctx context.Context, txid string) ([]byte, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/endorser_transaction_service.go -fake-name EndorserTransactionService . EndorserTransactionService

// EndorserTransactionService stores the endorser transactions of a channel.
//
// Implemented by FSC only; methods may be added in minor releases.
type EndorserTransactionService interface {
	// Exists reports whether a transaction is stored under txid. It also reports
	// false when the store cannot be read.
	Exists(ctx context.Context, txid string) bool
	// StoreTransaction stores raw, a serialized transaction, under txid. If txid
	// already has a transaction, it keeps the stored one and returns nil when
	// both endorse the same proposal with the same results, and an error wrapping
	// the storage driver's ErrConflict otherwise.
	StoreTransaction(ctx context.Context, txid string, raw []byte) error
	// LoadTransaction returns the transaction stored under txid. It may come
	// back in another encoding than the one stored, which
	// [TransactionManager.NewTransactionFromBytes] also reads.
	LoadTransaction(ctx context.Context, txid string) ([]byte, error)
}

// TransactionSpec describes a transaction to create.
type TransactionSpec struct {
	// TransactionType picks the factory in TransactionManager.NewTransaction;
	// the zero value matches none, so set it, usually to EndorserTransaction.
	TransactionType TransactionType
	// Creator is the identity that creates the transaction. Nil stays nil; no
	// factory substitutes a default identity.
	Creator view.Identity
	// Nonce is the transaction nonce; empty draws a random one.
	Nonce []byte
	// TxID is the transaction ID. Empty makes the Fabric factory compute it
	// from Nonce and Creator; another factory may compute it only when Creator
	// is set.
	TxID string
	// Channel names the channel the transaction is for.
	Channel string
}

// ProposalSpec names the chaincode invocation a transaction proposes.
type ProposalSpec struct {
	// Chaincode is the name of the chaincode to invoke.
	Chaincode string
	// Version is the chaincode version. On Fabric an empty Version is read
	// from the chaincode when endorsing; another driver may send it as given.
	Version string
	// Function is the chaincode function to call.
	Function string
	// Params are the function's arguments. Nil sets none, and replaces any
	// parameters appended before.
	Params []string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/transaction_manager.go -fake-name TransactionManager . TransactionManager

// TransactionManager creates transactions, envelopes and proposal responses.
//
// Implemented by FSC only; methods may be added in minor releases.
type TransactionManager interface {
	// ComputeTxID returns the txID of a transaction with id's nonce and creator, setting an
	// empty nonce to a random one.
	ComputeTxID(id *TxIDComponents) (string, error)
	// NewEnvelope returns an empty envelope, to fill with [Envelope.FromBytes].
	NewEnvelope() Envelope
	// NewProposalResponseFromBytes decodes a serialized proposal response.
	NewProposalResponseFromBytes(raw []byte) (ProposalResponse, error)
	// NewTransaction creates a transaction with the factory of spec.TransactionType.
	NewTransaction(ctx context.Context, spec TransactionSpec) (Transaction, error)
	// NewTransactionFromBytes decodes a transaction serialized by
	// [Transaction.Bytes]. The transaction is bound to the channel raw names;
	// channel must name a channel of this network but does not pick the
	// result's channel.
	NewTransactionFromBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	// NewTransactionFromEnvelopeBytes decodes the transaction in raw, a serialized
	// envelope, as [Transaction.SetFromEnvelopeBytes] does. The transaction is
	// bound to the envelope's channel; channel must name a channel of this
	// network but does not pick the result's channel.
	NewTransactionFromEnvelopeBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	// NewProcessedTransactionFromEnvelopePayload decodes the transaction in a
	// serialized envelope payload, and returns it with its header type.
	NewProcessedTransactionFromEnvelopePayload(envelopePayload []byte) (ProcessedTransaction, int32, error)
	// NewProcessedTransactionFromEnvelopeRaw decodes the transaction in a serialized
	// envelope.
	NewProcessedTransactionFromEnvelopeRaw(envelope []byte) (ProcessedTransaction, error)
	// NewProcessedTransaction decodes a serialized processed transaction.
	NewProcessedTransaction(pt []byte) (ProcessedTransaction, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/transaction.go -fake-name Transaction . Transaction

// Transaction is a transaction of a network: its proposal, read-write set,
// transient data and endorsements.
//
// Implemented by FSC only; methods may be added in minor releases.
type Transaction interface {
	// Creator returns the identity that created the transaction.
	Creator() view.Identity
	// Nonce returns the transaction nonce.
	Nonce() []byte
	// ID returns the transaction ID.
	ID() string
	// Network returns the name of the network the transaction is bound to.
	Network() string
	// Channel returns the name of the transaction's channel.
	Channel() string
	// Function returns the chaincode function the transaction invokes. Fabric does not
	// require a committed transaction to name one, so for a transaction read from an
	// envelope (SetFromEnvelopeBytes) it can be empty; a caller that dispatches on the
	// function must check it.
	Function() string
	// Parameters returns the arguments after the function. It can be empty, see Function.
	Parameters() [][]byte
	// FunctionAndParameters returns Function, and Parameters as strings.
	FunctionAndParameters() (string, []string)
	// Chaincode returns the name of the chaincode the transaction invokes, as its
	// invocation spec states it. Like Function, it can be empty for a transaction read
	// from an envelope.
	Chaincode() string
	// ChaincodeVersion returns the chaincode version the invocation spec states. It can be
	// empty, see Chaincode.
	ChaincodeVersion() string
	// SetFromBytes sets the transaction to raw, a serialized transaction of this
	// driver, and binds it to the channel raw names. It fails if a proposal
	// response is not bound to the transaction's signed proposal, or if raw has
	// proposal responses but no signed proposal. It verifies no signatures and
	// does not validate data received from another node.
	SetFromBytes(raw []byte) error
	// SetFromEnvelopeBytes sets the transaction to the one in raw, a serialized
	// Fabric endorser-transaction envelope; on Chaguar this excludes the envelope
	// Envelope returns. It fails if the proposal hash in the endorsed payload
	// differs from the envelope's proposal hash; it does not verify the
	// endorsement signatures.
	SetFromEnvelopeBytes(raw []byte) error
	// Proposal returns the transaction's proposal, or nil if it has none yet.
	Proposal() Proposal
	// SignedProposal returns the transaction's signed proposal, or nil if it has
	// none yet.
	SignedProposal() SignedProposal
	// SetProposal sets the chaincode invocation the transaction proposes.
	SetProposal(p ProposalSpec)
	// AppendParameter appends p to the parameters of the transaction.
	AppendParameter(p []byte)
	// SetParameterAt replaces the i-th parameter with p. It fails if there is no
	// such parameter.
	SetParameterAt(i int, p []byte) error
	// Transient returns the transient data of the transaction.
	Transient() TransientMap
	// Close releases the transaction's read-write set, if it has one.
	Close()
	// GetRWSet returns the read-write set of the transaction: the one of its
	// proposal responses, the one it was serialized with, or a new one, in that
	// order.
	GetRWSet(ctx context.Context) (RWSet, error)
	// Bytes returns the serialized transaction, transient data included, which
	// [TransactionManager.NewTransactionFromBytes] reads.
	Bytes() ([]byte, error)
	// Endorse is EndorseWithIdentity with the transaction's creator.
	Endorse(ctx context.Context) error
	// EndorseWithIdentity signs the proposal with identity if the transaction has
	// no signed proposal yet, adds identity's endorsement if the transaction has a
	// read-write set, and stores the transient data. Endorsing releases the
	// read-write set, as Close does.
	EndorseWithIdentity(ctx context.Context, identity view.Identity) error
	// EndorseProposal signs the transaction's proposal with its creator.
	EndorseProposal(ctx context.Context) error
	// EndorseProposalResponseWithIdentity adds identity's endorsement of the
	// transaction's read-write set, then releases the read-write set as Close does.
	// The transaction must have a signed proposal.
	EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error
	// AppendProposalResponse adds response, a proposal response of the same driver,
	// unless the transaction already has one of the same endorser. It returns an
	// error if response endorses another transaction: on Fabric, if its proposal
	// hash is not the hash of the transaction's signed proposal; on Chaguar, if its
	// Response.Payload is not the transaction ID. Fabric skips the check while the
	// transaction has no signed proposal, Chaguar while it has no ID.
	AppendProposalResponse(response ProposalResponse) error
	// ProposalResponses returns the proposal responses of the transaction.
	ProposalResponses() ([]ProposalResponse, error)
	// ProposalResponse returns the serialized proposal response this transaction
	// last produced by endorsing.
	ProposalResponse() ([]byte, error)
	// BytesNoTransient is Bytes without the transient data.
	BytesNoTransient() ([]byte, error)
	// Envelope returns the envelope that submits the transaction with its
	// endorsements.
	Envelope() (Envelope, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/signed_proposal.go -fake-name SignedProposal . SignedProposal

// SignedProposal is a signed transaction proposal.
//
// Implemented by FSC only; methods may be added in minor releases.
type SignedProposal interface {
	// ProposalBytes returns the serialized proposal.
	ProposalBytes() []byte
	// Signature returns the signature over ProposalBytes.
	Signature() []byte
	// ProposalHash returns the Fabric proposal hash, which covers the proposal
	// without its transient data. Fabric endorsements carry it in their payload;
	// Chaguar endorsements do not.
	ProposalHash() []byte
	// ChaincodeName returns the name of the chaincode the proposal invokes.
	ChaincodeName() string
	// ChaincodeVersion returns the chaincode version the proposal names, possibly
	// empty.
	ChaincodeVersion() string
	// Internal returns the internal representation of the signed proposal
	Internal() any
}
