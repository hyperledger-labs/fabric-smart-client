/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type TransactionType int32

const (
	EndorserTransaction = TransactionType(common.HeaderType_ENDORSER_TRANSACTION)
)

type Envelope interface {
	TxID() string
	Nonce() []byte
	Creator() []byte
	Results() []byte
	Bytes() ([]byte, error)
	FromBytes(raw []byte) error
	String() string
}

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

type Proposal interface {
	Header() []byte
	Payload() []byte
}

type TransientMap map[string][]byte

type MetadataService interface {
	Exists(ctx context.Context, txid string) bool
	StoreTransient(ctx context.Context, txid string, transientMap TransientMap) error
	LoadTransient(ctx context.Context, txid string) (TransientMap, error)
	// PutFieldMapping persists a hash-hiding field-mapping preimage keyed by
	// (ns, key, valueDigest), where valueDigest = sha256(committed on-ledger value).
	// Keying by the digest keeps overwrites/deletes unambiguous: a reader resolves
	// the exact preimage for the value it actually observes on the ledger.
	// Populated by deployments whose nodes are stateless and resolve hash-hiding from a
	// trusted committed read rather than local transient; the chaincode-endorsement path
	// does not use it.
	PutFieldMapping(ctx context.Context, ns, key string, valueDigest []byte, mapping TransientMap) error
	// GetFieldMapping returns the field-mapping previously persisted for
	// (ns, key, valueDigest). Implementations are not required to be miss-safe:
	// the default store returns an error when no mapping exists, so callers
	// should treat an error as "no mapping" rather than a hard failure.
	GetFieldMapping(ctx context.Context, ns, key string, valueDigest []byte) (TransientMap, error)
}

// EnvelopeService stores the envelopes of a channel's transactions, keyed by
// transaction ID.
type EnvelopeService interface {
	// Exists reports whether an envelope is stored for txid. An error means the
	// store could not be read, so the answer is unknown: callers must not treat
	// it as a missing envelope.
	Exists(ctx context.Context, txid string) (bool, error)
	StoreEnvelope(ctx context.Context, txid string, env any) error
	LoadEnvelope(ctx context.Context, txid string) ([]byte, error)
}

type EndorserTransactionService interface {
	Exists(ctx context.Context, txid string) bool
	StoreTransaction(ctx context.Context, txid string, raw []byte) error
	LoadTransaction(ctx context.Context, txid string) ([]byte, error)
}

type TransactionFactory interface {
	NewTransaction(ctx context.Context, channel string, nonce, creator []byte, txid string, rawRequest []byte) (Transaction, error)
}

type TransactionManager interface {
	// ComputeTxID returns the txID of a transaction with id's nonce and creator, setting an
	// empty nonce to a random one.
	ComputeTxID(id *TxIDComponents) (string, error)
	NewEnvelope() Envelope
	NewProposalResponseFromBytes(raw []byte) (ProposalResponse, error)
	NewTransaction(ctx context.Context, transactionType TransactionType, creator view.Identity, nonce []byte, txid, channel string, rawRequest []byte) (Transaction, error)
	NewTransactionFromBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	NewTransactionFromEnvelopeBytes(ctx context.Context, channel string, raw []byte) (Transaction, error)
	AddTransactionFactory(tt TransactionType, factory TransactionFactory)
	NewProcessedTransactionFromEnvelopePayload(envelopePayload []byte) (ProcessedTransaction, int32, error)
	NewProcessedTransactionFromEnvelopeRaw(envelope []byte) (ProcessedTransaction, error)
	NewProcessedTransaction(pt []byte) (ProcessedTransaction, error)
}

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
	Results() ([]byte, error)
	From(payload Transaction) (err error)
	SetFromBytes(raw []byte) error
	SetFromEnvelopeBytes(raw []byte) error
	Proposal() Proposal
	SignedProposal() SignedProposal
	SetProposal(chaincode, version, function string, params ...string)
	AppendParameter(p []byte)
	SetParameterAt(i int, p []byte) error
	Transient() TransientMap
	ResetTransient()
	SetRWSet(ctx context.Context) error
	RWS() RWSet
	Done() error
	Close()
	Raw() ([]byte, error)
	GetRWSet(ctx context.Context) (RWSet, error)
	Bytes() ([]byte, error)
	Endorse(ctx context.Context) error
	EndorseWithIdentity(ctx context.Context, identity view.Identity) error
	EndorseWithSigner(ctx context.Context, identity view.Identity, s Signer) error
	EndorseProposal(ctx context.Context) error
	EndorseProposalWithIdentity(ctx context.Context, identity view.Identity) error
	EndorseProposalResponse(ctx context.Context) error
	EndorseProposalResponseWithIdentity(ctx context.Context, identity view.Identity) error
	AppendProposalResponse(response ProposalResponse) error
	ProposalHasBeenEndorsedBy(party view.Identity) error
	StoreTransient(ctx context.Context) error
	ProposalResponses() ([]ProposalResponse, error)
	ProposalResponse() ([]byte, error)
	BytesNoTransient() ([]byte, error)
	Envelope() (Envelope, error)
}

type SignedProposal interface {
	ProposalBytes() []byte
	Signature() []byte
	ProposalHash() []byte
	ChaincodeName() string
	ChaincodeVersion() string
	// Internal returns the internal representation of the signed proposal
	Internal() any
}
