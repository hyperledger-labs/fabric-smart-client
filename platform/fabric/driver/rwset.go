/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver

import (
	"context"
)

//go:generate counterfeiter -header ../../../scripts/mock-header.txt -o ../../../internal/fabric/mock/rwset_loader.go -fake-name RWSetLoader . RWSetLoader

type RWSetLoader interface {
	GetRWSetFromEnv(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	GetRWSetFromETx(ctx context.Context, txID TxID) (RWSet, ProcessTransaction, error)
	GetInspectingRWSetFromEnv(ctx context.Context, id TxID, envelopeRaw []byte) (RWSet, ProcessTransaction, error)
}
