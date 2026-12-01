/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// Finality is the input of FinalityView.
type Finality struct {
	// TxID is the ID of the transaction to wait for.
	TxID string
}

// FinalityView waits until a transaction is final on the default channel.
type FinalityView struct {
	*Finality
}

func (f *FinalityView) Call(viewCtx view.Context) (any, error) {
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default channel")
	}
	return nil, ch.Finality().IsFinal(viewCtx.Context(), f.TxID)
}

// FinalityViewFactory creates a FinalityView from a JSON-encoded Finality.
type FinalityViewFactory struct{}

func (*FinalityViewFactory) NewView(in []byte) (view.View, error) {
	f := &FinalityView{Finality: &Finality{}}
	if err := json.Unmarshal(in, f.Finality); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
