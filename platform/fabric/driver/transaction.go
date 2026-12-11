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

type TransactionType int32

const (
	EndorserTransaction = TransactionType(cb.HeaderType_ENDORSER_TRANSACTION)
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/envelope.go -fake-name Envelope . Envelope

type Envelope interface {
	TxID() string
	Bytes() ([]byte, error)
	FromBytes(raw []byte) error
	String() string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/proposal_response.go -fake-name ProposalResponse . ProposalResponse

type ProposalResponse interface {
	Endorser() []byte
	Payload() []byte
	EndorserSignature() []byte
	Results() []byte
	ResponseStatus() int32
	ResponseMessage() string
	Bytes() ([]byte, error)
	VerifyEndorsement(provider VerifierProvider) error
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/proposal.go -fake-name Proposal . Proposal

type Proposal interface {
	Header() []byte
	Payload() []byte
}

type TransientMap map[string][]byte

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/metadata_service.go -fake-name MetadataService . MetadataService

type MetadataService interface {
	Exists(ctx context.Context, txid string) bool
	StoreTransient(ctx context.Context, txid string, transientMap TransientMap) error
	LoadTransient(ctx context.Context, txid string) (TransientMap, error)
	// PutFieldMapping persists a hash-hiding field-mapping preimage keyed by
	// (ns, key, valueDigest), where valueDigest = sha256(committed on-ledger value).
	// Keying by the digest keeps overwrites/deletes unambiguous: a reader resolves
	// the exact preimage for the value it actually observes on the ledger.
	PutFieldMapping(ctx context.Context, ns, key string, valueDigest []byte, mapping TransientMap) error
	// GetFieldMapping returns the field-mapping previously persisted for
	// (ns, key, valueDigest). A missing mapping may be reported as an error, so
	// callers should treat an error as "no mapping" rather than a hard failure.
	GetFieldMapping(ctx context.Context, ns, key string, valueDigest []byte) (TransientMap, error)
}

// EnvelopeService stores the envelopes of a channel's transactions, keyed by
// transaction ID.
type EnvelopeService interface {
	// Exists reports whether an envelope is stored for txid. An error means the
	// store could not be read, so the answer is unknown: callers must not treat
	// it as a missing envelope.
	Exists(ctx context.Context, txid string) (bool, error)
	StoreEnvelope(ctx context.Context, txid string, env []byte) error
	LoadEnvelope(ctx context.Context, txid string) ([]byte, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/endorser_transaction_service.go -fake-name EndorserTransactionService . EndorserTransactionService

type EndorserTransactionService interface {
	Exists(ctx context.Context, txid string) bool
	StoreTransaction(ctx context.Context, txid string, raw []byte) error
	LoadTransaction(ctx context.Context, txid string) ([]byte, error)
}

// TransactionSpec describes a transaction to create.
type TransactionSpec struct {
	// TransactionType picks the factory in TransactionManager.NewTransaction;
	// the zero value matches none, so set it, usually to EndorserTransaction.
	// A TransactionFactory ignores it.
	TransactionType TransactionType
	// Creator is the identity that creates the transaction. Nil stays nil; no
	// factory substitutes a default identity.
	Creator view.Identity
	// Nonce is the transaction nonce; empty draws a random one.
	Nonce []byte
	// TxID is the transaction ID. Empty makes the Fabric factory compute it
	// from Nonce and Creator, and the Chaguar factory compute it only when
	// Creator is set.
	TxID string
	// Channel names the channel the transaction is for.
	Channel string
}

// ProposalSpec names the chaincode invocation a transaction proposes.
type ProposalSpec struct {
	// Chaincode is the name of the chaincode to invoke.
	Chaincode string
	// Version is the chaincode version. On Fabric an empty Version is read
	// from the chaincode when endorsing; Chaguar sends it as given.
	Version string
	// Function is the chaincode function to call.
	Function string
	// Params are the function's arguments. Nil sets none, and replaces any
	// parameters appended before.
	Params []string
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/transaction_factory.go -fake-name TransactionFactory . TransactionFactory

type TransactionFactory interface {
	// NewTransaction creates a transaction on spec.Channel. It ignores
	// spec.TransactionType, which the TransactionManager picks the factory by.
	NewTransaction(ctx context.Context, spec TransactionSpec) (Transaction, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/transaction_manager.go -fake-name TransactionManager . TransactionManager

type TransactionManager interface {
	// ComputeTxID returns the txID of a transaction with id's nonce and creator, setting an
	// empty nonce to a random one.
	ComputeTxID(id *TxIDComponents) (string, error)
	NewEnvelope() Envelope
	NewProposalResponseFromBytes(raw []byte) (ProposalResponse, error)
	// NewTransaction creates a transaction with the factory of spec.TransactionType.
	NewTransaction(ctx context.Context, spec TransactionSpec) (Transaction, error)
	NewTransactionFromBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	NewTransactionFromEnvelopeBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	AddTransactionFactory(tt TransactionType, factory TransactionFactory)
	NewProcessedTransactionFromEnvelopePayload(envelopePayload []byte) (ProcessedTransaction, int32, error)
	NewProcessedTransactionFromEnvelopeRaw(envelope []byte) (ProcessedTransaction, error)
	NewProcessedTransaction(pt []byte) (ProcessedTransaction, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/transaction.go -fake-name Transaction . Transaction

type Transaction interface {
	Creator() view.Identity
	Nonce() []byte
	ID() string
	Network() string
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
	SetFromBytes(raw []byte) error
	SetFromEnvelopeBytes(raw []byte) error
	Proposal() Proposal
	SignedProposal() SignedProposal
	SetProposal(p ProposalSpec)
	AppendParameter(p []byte)
	SetParameterAt(i int, p []byte) error
	Transient() TransientMap
	Close()
	GetRWSet(ctx context.Context) (RWSet, error)
	Bytes() ([]byte, error)
	Endorse(ctx context.Context) error
	EndorseWithIdentity(ctx context.Context, identity view.Identity) error
	EndorseProposal(ctx context.Context) error
	EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error
	AppendProposalResponse(response ProposalResponse) error
	ProposalResponses() ([]ProposalResponse, error)
	ProposalResponse() ([]byte, error)
	BytesNoTransient() ([]byte, error)
	Envelope() (Envelope, error)
}

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/signed_proposal.go -fake-name SignedProposal . SignedProposal

type SignedProposal interface {
	ProposalBytes() []byte
	Signature() []byte
	ProposalHash() []byte
	ChaincodeName() string
	ChaincodeVersion() string
	// Internal returns the internal representation of the signed proposal
	Internal() any
}
