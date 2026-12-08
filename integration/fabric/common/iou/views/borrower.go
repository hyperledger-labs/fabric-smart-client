/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/json"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou/states"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Create contains the input to create an IOU state
type Create struct {
	// Identity is the label of the borrower's identity to use.
	// Empty means the default identity.
	Identity string
	// Amount the borrower owes the lender
	Amount uint
	// Lender is the identity of the lender's FSC node
	Lender view.Identity
	// Approver is the identity of the approver's FSC node
	Approver view.Identity
}

type CreateIOUView struct {
	Create
}

func (i *CreateIOUView) Call(viewCtx view.Context) (any, error) {
	// As a first step operation, the borrower contacts the lender's FSC node
	// to exchange the identities to use to assign ownership of the freshly created IOU state.
	borrower, lender, err := state.ExchangeRecipientIdentities(viewCtx, i.Lender, state.WithIdentity(i.Identity))
	assert.NoError(err, "failed exchanging recipient identity")

	// The borrower creates a new transaction
	tx, err := state.NewTransaction(viewCtx)
	assert.NoError(err, "failed creating a new transaction")

	// Sets the namespace where the state should be stored
	tx.SetNamespace("iou")

	// Specifies the command this transaction wants to execute.
	// In particular, the borrower wants to create a new IOU state owned by the borrower and the lender
	// The approver will use this information to decide how validate the transaction
	assert.NoError(tx.AddCommand("create", borrower, lender))

	// The borrower prepares the IOU state
	iou := &states.IOU{
		Amount:  i.Amount,
		Parties: []view.Identity{borrower, lender},
	}
	// and add it to the transaction. At this stage, the ID gets set automatically.
	assert.NoError(tx.AddOutput(viewCtx.Context(), iou))

	// The borrower is ready to collect all the required signatures.
	// Namely from the borrower itself, the lender, and the approver. In this order.
	// All signatures are required.
	_, err = viewCtx.RunView(state.NewCollectEndorsementsView(tx, borrower, lender, i.Approver))
	assert.NoError(err)

	// Check committer events
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	assert.NoError(err)
	committer := ch.Committer()
	listener := views.NewFinalityListener(tx.ID())
	assert.NoError(committer.AddFinalityListener(viewCtx.Context(), tx.ID(), listener), "failed to add committer listener")
	defer func() { _ = committer.RemoveFinalityListener(viewCtx.Context(), tx.ID(), listener) }()

	// At this point the borrower can send the transaction to the ordering service and wait for finality.
	_, err = viewCtx.RunView(state.NewOrderingAndFinalityWithTimeoutView(tx, 1*time.Minute))
	assert.NoError(err)

	assert.NoError(listener.Expect(viewCtx.Context(), driver.Valid, time.Minute), "listener did not report Valid")

	// Return the state ID
	return iou.LinearID, nil
}

type CreateIOUViewFactory struct{}

func (*CreateIOUViewFactory) NewView(in []byte) (view.View, error) {
	f := &CreateIOUView{}
	err := json.Unmarshal(in, &f.Create)
	assert.NoError(err)
	return f, nil
}

// Update contains the input to update an IOU state
type Update struct {
	// LinearID is the unique identifier of the IOU state
	LinearID string
	// Amount is the new amount. It should smaller than the current amount
	Amount uint
	// Approver is the identity of the approver's FSC node
	Approver view.Identity
}

type UpdateIOUView struct {
	Update
}

func (u UpdateIOUView) Call(viewCtx view.Context) (any, error) {
	// The borrower starts by creating a new transaction to update the IOU state
	tx, err := state.NewTransaction(viewCtx)
	assert.NoError(err)

	// Sets the namespace where the state is stored
	tx.SetNamespace("iou")

	// To update the state, the borrower, first add a dependency to the IOU state of interest.
	iouState := &states.IOU{}
	assert.NoError(tx.AddInputByLinearID(viewCtx.Context(), u.LinearID, iouState))
	// The borrower sets the command to the operation to be performed
	assert.NoError(tx.AddCommand("update", iouState.Owners()...))

	// Then, the borrower updates the amount,
	iouState.Amount = u.Amount

	// and add the modified IOU state as output of the transaction.
	err = tx.AddOutput(viewCtx.Context(), iouState)
	assert.NoError(err)

	// The borrower is ready to collect all the required signatures.
	// Namely from the borrower itself, the lender, and the approver. In this order.
	// All signatures are required.
	_, err = viewCtx.RunView(state.NewCollectEndorsementsView(tx, iouState.Owners()[0], iouState.Owners()[1], u.Approver))
	assert.NoError(err)

	// Check committer events
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	assert.NoError(err)
	committer := ch.Committer()
	listener := views.NewFinalityListener(tx.ID())
	assert.NoError(committer.AddFinalityListener(viewCtx.Context(), tx.ID(), listener), "failed to add committer listener")
	defer func() { _ = committer.RemoveFinalityListener(viewCtx.Context(), tx.ID(), listener) }()

	// At this point the borrower can send the transaction to the ordering service and wait for finality.
	_, err = viewCtx.RunView(state.NewOrderingAndFinalityWithTimeoutView(tx, 1*time.Minute))
	assert.NoError(err, "failed ordering and finalizing")
	assert.NoError(listener.Expect(viewCtx.Context(), driver.Valid, time.Minute), "listener did not report Valid")

	// Registering a listener for a transaction that is already final must report its
	// status: see the contract in platform/fabric/driver/ledger_committer.go and issue #1714.
	postListener := views.NewFinalityListener(tx.ID())
	assert.NoError(committer.AddFinalityListener(viewCtx.Context(), tx.ID(), postListener), "failed to add committer listener")
	defer func() { _ = committer.RemoveFinalityListener(viewCtx.Context(), tx.ID(), postListener) }()
	assert.NoError(postListener.Expect(viewCtx.Context(), driver.Valid, time.Minute), "already-final listener did not report Valid")

	return tx.ID(), nil
}

type UpdateIOUViewFactory struct{}

func (*UpdateIOUViewFactory) NewView(in []byte) (view.View, error) {
	f := &UpdateIOUView{}
	err := json.Unmarshal(in, &f.Update)
	assert.NoError(err)
	return f, nil
}
