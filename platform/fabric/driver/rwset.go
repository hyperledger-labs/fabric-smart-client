/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/rwset_loader.go -fake-name RWSetLoader . RWSetLoader

// RWSetLoader loads the read-write set of a transaction.
//
// Implemented by FSC only; methods may be added in minor releases.
type RWSetLoader interface {
	// GetRWSetFromEnv returns the read-write set and the transaction of txID, read
	// from the envelope the channel's [EnvelopeService] stores for it. It fails if
	// no envelope is stored.
	GetRWSetFromEnv(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	// GetRWSetFromETx returns the read-write set and the transaction of txID, read
	// from the endorser transaction the channel's [EndorserTransactionService]
	// stores for it. It fails if none is stored.
	GetRWSetFromETx(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	// GetInspectingRWSetFromEnv returns the read-write set and the transaction of
	// envelopeRaw, an envelope of transaction id on this channel, as an RWSet from
	// [Vault.InspectRWSet]. It fails if the envelope is for another channel.
	GetInspectingRWSetFromEnv(ctx context.Context, id TxID, envelopeRaw []byte) (RWSet, ProcessTransaction, error)
}
