/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package finality

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/maps"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/collections/sets"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core/generic/events"
)

//nolint:revive // error-naming: renaming this exported error var to the ErrFoo form is an API break; see follow-up
var TxNotFound = errors.New("tx not found")

type DeliveryScanQueryByID[T events.EventInfo] struct {
	Logger   logging.Logger
	Delivery *fabric.Delivery
	Mapper   events.EventInfoMapper[T]
}

func (q *DeliveryScanQueryByID[T]) QueryByID(ctx context.Context, lastBlock driver.BlockNum, evicted map[driver.TxID][]events.ListenerEntry[T]) (<-chan []T, error) {
	txIDs := maps.Keys(evicted)
	results := sets.New(txIDs...)
	ch := make(chan []T, len(txIDs))
	go q.runQueryByID(ctx, results, ch, lastBlock)
	return ch, nil
}

func (q *DeliveryScanQueryByID[T]) runQueryByID(ctx context.Context, results sets.Set[string], ch chan []T, lastBlock uint64) {
	defer close(ch)

	startingBlock := max(1, lastBlock-10)
	err := q.Delivery.ScanFromBlock(ctx, startingBlock, func(tx *fabric.ProcessedTransaction) (bool, error) {
		if !results.Contains(tx.TxID()) {
			return false, nil
		}

		q.Logger.Debugf("Received result for tx [%s, %v, %d]...", tx.TxID(), tx.ValidationCode(), len(tx.Results()))
		infos, err := q.Mapper.MapProcessedTx(tx)
		if err != nil {
			return true, errors.Wrapf(err, "failed mapping tx [%s]", tx.TxID())
		}
		ch <- infos
		results.Remove(tx.TxID())

		return results.Length() == 0, nil
	})
	if err != nil {
		q.Logger.Errorf("failed scanning: %v", err)
	}
}
