/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package state models business objects as states kept in the vault of a
// namespace. A Transaction adds, updates and deletes states as outputs
// and reads them as inputs; the namespace stores each state as JSON, or with its
// Bytes method if it implements [Serializable], and can record a contract name and
// a state-based endorsement policy in the state's metadata (see [WithContract] and
// [WithStateBasedEndorsement]). The parties exchange the
// transaction with ReceiveTransaction and SendAndReceiveTransaction, collect each
// other's endorsements with NewCollectEndorsementsView, and order it with
// NewOrderingAndFinalityView. A view reads the committed states of a channel through GetVault or
// GetVaultForChannel.
//
// The recipient views prove that each party controls the identity it sends.
// SignRecipientProof and VerifyRecipientProof produce and check that proof for
// applications that run their own recipient exchange.
package state
