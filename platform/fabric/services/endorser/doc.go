/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package endorser builds endorser transactions between FSC nodes. A view creates
// a Transaction with NewTransaction, fills its read-write set, collects the
// endorsements of the parties with the endorsement views, and orders it and waits
// for its finality with the ordering and finality views. The responder side
// receives the transaction with NewTransactionFromBytes and answers with its
// endorsement.
package endorser
