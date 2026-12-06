/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/deferred"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// ErrNotImplemented signals that a function is not implemented
var ErrNotImplemented = errors.New("not implemented")

// ErrTxNotFound signals that the ledger holds no transaction with the requested ID. The
// Chaguar ledger's GetTransactionByID returns an error wrapping it when the committer
// answers that it has no such transaction; the Fabric ledger does not use it.
var ErrTxNotFound = errors.New("tx not found")

// ErrFinalityTimeout signals that waiting for transaction finality timed out.
//
// The timeout error returned by IsFinal wraps it and names the last known
// status of the transaction.
var ErrFinalityTimeout = errors.New("finality timeout")

// ErrTransactionInvalid signals that a transaction has status Invalid, for
// instance because a concurrent transaction changed a key it read first.
//
// IsFinal wraps it when the status of the transaction is Invalid, on Fabric and
// on Chaguar, and for no other outcome: a timeout, an Unknown status or a
// failed broadcast does not wrap it. The error text names the transaction and,
// where known, the reason. A caller can rebuild such a transaction and submit
// it again.
//
// A duplicate-txID verdict that this node did not check against its vault
// does not wrap it, because the envelope rejected as a duplicate may be a copy
// of a transaction that committed as valid: the DUPLICATE_TXID of the peer that
// IsFinal asks on Fabric, and REJECTED_DUPLICATE_TX_ID on Chaguar.
//
// On Fabric, Invalid is this node's verdict. A transaction that Fabric
// committed as valid is Invalid on a node that refused to commit it because
// its read-write set does not match the endorsed one or another envelope is
// stored under its ID; only a faulty or dishonest endorser causes this. A
// transaction discarded with DiscardTx before a block orders it is Invalid
// too, and becomes Valid if a block then orders it as valid.
var ErrTransactionInvalid = errors.New("transaction invalid")

// ErrNotInitialized signals that a service cannot answer yet because the
// configuration it depends on has not been loaded.
//
// This is a transient startup condition, not a permanent failure: channel
// configuration is loaded asynchronously after the owning service is
// constructed, so a caller racing that load observes it legitimately. Callers
// that can tolerate the race should test for it with errors.Is and retry.
//
// A service that was offered a configuration and refused it reports
// ErrConfigRejected instead, so that a caller acting on this one is never told
// to retry something that retrying cannot fix.
//
// FSC's internal configuration holder returns this same value.
var ErrNotInitialized = deferred.ErrNotLoaded

// ErrConfigRejected signals that a service cannot answer because the only
// configuration it has been offered was refused: a configuration block that
// would not parse or failed validation, or one naming something the service
// cannot serve, such as an unsupported consensus type.
//
// Unlike ErrNotInitialized this is not a startup race, and retrying the call
// will not clear it. It is not permanent either: the service recovers as soon as
// a later configuration update is accepted, so a caller should surface it rather
// than either retrying in a loop or treating the node as dead.
//
// The error returned by the update that was refused is wrapped, so the reason
// travels with the sentinel.
//
// FSC's internal configuration holder returns this same value.
var ErrConfigRejected = deferred.ErrRejected
