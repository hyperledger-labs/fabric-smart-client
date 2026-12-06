/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
	"fmt"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	driver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver/ledger"
)

// ValidationCode of transaction
type ValidationCode = int

const (
	_       ValidationCode = iota
	Valid                  // Transaction is valid and committed
	Invalid                // Transaction is invalid and has been discarded
	Busy                   // Transaction does not yet have a validity state
	Unknown                // Transaction is unknown
)

var ValidationCodeProvider = driver.NewValidationCodeProvider(map[ValidationCode]driver.TxStatusCode{
	Valid:   driver.Valid,
	Invalid: driver.Invalid,
	Busy:    driver.Busy,
	Unknown: driver.Unknown,
})

// ValidationFlags is the per-transaction validation code vector carried in a block's
// TRANSACTIONS_FILTER metadata entry, one Fabric TxValidationCode per transaction in
// block.Data.Data.
type ValidationFlags []uint8

// MapValidationCode maps a Fabric TxValidationCode to a [ValidationCode], [Valid] for VALID
// and [Invalid] for any other code, and returns the code's Fabric name, or "" for a code
// Fabric does not define.
func MapValidationCode(code int32) (ValidationCode, string) {
	if pb.TxValidationCode(code) == pb.TxValidationCode_VALID {
		return Valid, pb.TxValidationCode_name[code]
	}
	return Invalid, pb.TxValidationCode_name[code]
}

// StatusName returns a human-readable name for code.
func StatusName(code ValidationCode) string {
	switch code {
	case Valid:
		return "valid"
	case Invalid:
		return "invalid"
	case Busy:
		return "busy"
	case Unknown:
		return "unknown"
	default:
		return fmt.Sprintf("unknown(%d)", code)
	}
}

// TransactionStatusChanged is sent when the status of a transaction changes
type TransactionStatusChanged struct {
	ThisTopic         string
	TxID              string
	VC                ValidationCode
	ValidationMessage string
}

// Topic returns the topic for the transaction status change
func (t *TransactionStatusChanged) Topic() string {
	return t.ThisTopic
}

// Message returns the message for the transaction status change
func (t *TransactionStatusChanged) Message() any {
	return t
}

// FinalityListener is the interface that must be implemented to receive transaction status notifications
type FinalityListener = driver.FinalityListener[ValidationCode]

// TransactionFilter is used to filter unknown transactions.
// If the filter accepts, the transaction is processed by the commit pipeline anyway.
type TransactionFilter = driver.TransactionFilter

// Committer models the committer service
type Committer interface {
	Start(ctx context.Context) error

	// ProcessNamespace registers namespaces whose transactions are committed even if this node
	// holds no record of them, such as transactions it did not take part in. A node that
	// lost its vault replays the channel from the genesis block and rebuilds only the
	// transactions that a registered namespace or a transaction filter selects.
	ProcessNamespace(nss ...driver.Namespace) error

	// AddTransactionFilter adds a new transaction filter to this commit pipeline.
	// The transaction filter is used to check if an unknown transaction needs to be processed anyway
	AddTransactionFilter(tf TransactionFilter) error

	// Status returns a validation code this committer bind to the passed transaction id, plus
	// a list of dependent transaction ids if they exist.
	Status(ctx context.Context, txID driver.TxID) (ValidationCode, string, error)

	// AddFinalityListener registers a listener for transaction status for the passed transaction id.
	// If the status is already valid or invalid, the listener is called immediately.
	// When the listener is invoked, then it is also removed.
	// The transaction id must not be empty.
	AddFinalityListener(txID string, listener FinalityListener) error

	// RemoveFinalityListener unregisters the passed listener.
	RemoveFinalityListener(txID string, listener FinalityListener) error

	// DiscardTx marks the transaction Invalid in the vault, with message as the
	// reason. It returns an error if the status cannot be written. Until a block
	// orders the transaction, IsFinal and finality listeners report it as
	// Invalid. If the block marks it valid, the committer commits it and the
	// status becomes Valid, unless its ordered read-write set does not match the
	// stored envelope.
	DiscardTx(ctx context.Context, txID driver.TxID, message string) error

	CommitTX(ctx context.Context, txID driver.TxID, block driver.BlockNum, indexInBlock driver.TxNum, envelope *common.Envelope) error
}
