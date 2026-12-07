/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ForgedLenderSignatureCreateIOUView exists for the suite only. It runs CreateIOUView, but forwards
// the real lender identity to the approver with the borrower's own FSC signature as the lender's:
// a valid signature by a known FSC peer, but not the lender. The approver must refuse it with
// "invalid lender FSC signature".
type ForgedLenderSignatureCreateIOUView struct {
	CreateIOUView
}

// Call runs the create with the forged lender FSC signature.
func (v *ForgedLenderSignatureCreateIOUView) Call(viewCtx view.Context) (any, error) {
	return v.create(viewCtx, true)
}

// ForgedLenderSignatureCreateIOUViewFactory builds a ForgedLenderSignatureCreateIOUView from its
// JSON input.
type ForgedLenderSignatureCreateIOUViewFactory struct{}

// NewView unmarshals in into a ForgedLenderSignatureCreateIOUView.
func (*ForgedLenderSignatureCreateIOUViewFactory) NewView(in []byte) (view.View, error) {
	v := &ForgedLenderSignatureCreateIOUView{}
	if err := json.Unmarshal(in, v); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling the create input")
	}

	return v, nil
}
