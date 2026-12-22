/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
	"fmt"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	vstore "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

// ValidationCode is the validation status of a transaction.
type ValidationCode int

// The validation codes a transaction can have.
const (
	_       ValidationCode = iota
	Valid                  // Transaction is valid and committed
	Invalid                // Transaction is invalid and has been discarded
	Busy                   // Transaction does not yet have a validity state
	Unknown                // Transaction is unknown
)

// ValidationFlags is the per-transaction validation code vector carried in a block's
// TRANSACTIONS_FILTER metadata entry, one code per transaction in block.Data.Data. The
// network driver defines the codes; on Fabric each is a TxValidationCode.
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

// String returns the name of c: valid, invalid, busy, unknown, or unknown(n) for a code
// with no name.
func (c ValidationCode) String() string {
	switch c {
	case Valid:
		return "valid"
	case Invalid:
		return "invalid"
	case Busy:
		return "busy"
	case Unknown:
		return "unknown"
	default:
		return fmt.Sprintf("unknown(%d)", int(c))
	}
}

// Committer models the committer service
//
// Implemented by FSC only; methods may be added in minor releases.
type Committer interface {
	// Start starts the committer's background work, which runs until ctx ends. It
	// does not block.
	Start(ctx context.Context) error

	// ProcessNamespace registers namespaces whose transactions are committed even if this node
	// holds no record of them, such as transactions it did not take part in. On a Fabric
	// network, a node that lost its vault replays the channel from the genesis block and
	// rebuilds the transactions of a registered namespace, together with those whose envelope
	// it already stores and those that read a key containing "initialized". A driver that
	// cannot replay the channel does nothing and returns nil.
	ProcessNamespace(nss ...vstore.Namespace) error

	// AddFinalityListener registers a listener for transaction status for the passed transaction id.
	// The listener is called asynchronously, also when the status is already valid or invalid.
	// When the listener is invoked, then it is also removed.
	// The transaction id must not be empty.
	AddFinalityListener(ctx context.Context, txID string, listener FinalityListener) error

	// RemoveFinalityListener unregisters the passed listener.
	RemoveFinalityListener(ctx context.Context, txID string, listener FinalityListener) error
}
