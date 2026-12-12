/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type orderingView struct {
	tx       *Transaction
	finality bool
	timeout  time.Duration
}

func (o *orderingView) Call(viewCtx view.Context) (any, error) {
	fns, err := fabric.GetFabricNetworkService(viewCtx, o.tx.Network())
	if err != nil {
		return nil, errors.WithMessagef(err, "fabric network service [%s] not found", o.tx.Network())
	}
	tx := o.tx
	if err := fns.Ordering().Broadcast(viewCtx.Context(), tx.Transaction); err != nil {
		return nil, errors.WithMessagef(err, "failed broadcasting to [%s:%s]", o.tx.Network(), o.tx.Channel())
	}
	if o.finality {
		return viewCtx.RunView(NewFinalityWithTimeoutView(tx, o.timeout))
	}
	return tx, nil
}

// NewOrderingAndFinalityView returns a view that broadcasts tx to the ordering service and then
// runs [NewFinalityView] on it.
func NewOrderingAndFinalityView(tx *Transaction) view.View {
	return &orderingView{tx: tx, finality: true}
}

// NewOrderingAndFinalityWithTimeoutView is [NewOrderingAndFinalityView] with the finality wait
// bounded by timeout, as in [NewFinalityWithTimeoutView].
func NewOrderingAndFinalityWithTimeoutView(tx *Transaction, timeout time.Duration) view.View {
	return &orderingView{tx: tx, finality: true, timeout: timeout}
}

// NewOrderingView returns a view that broadcasts tx to the ordering service and returns tx,
// without waiting for finality.
func NewOrderingView(tx *Transaction) view.View {
	return &orderingView{tx: tx, finality: false}
}
