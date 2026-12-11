/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package rejection holds the kinds of the Fabric platform's security checks,
// which it reports to the view platform's security.Rejections.
package rejection

import "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/security"

const (
	// KindInvalidTx is a received transaction that failed validation.
	KindInvalidTx security.Kind = "invalid_tx"
	// KindRecipientProof is a recipient identity without a valid proof of ownership.
	KindRecipientProof security.Kind = "recipient_proof"
	// KindStoreConflict is a write that conflicts with the value a write-once
	// store already holds under the same key.
	KindStoreConflict security.Kind = "store_conflict"
)
