/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/integration/assert"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/iou/states"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fabric/common/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabricx"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

type ApproverView struct{}

func (*ApproverView) Call(viewCtx view.Context) (any, error) {
	// When the borrower runs the CollectEndorsementsView, at some point, the borrower sends the assembled transaction
	// to the approver. Therefore, the approver waits to receive the transaction.
	tx, err := state.ReceiveTransaction(viewCtx)
	assert.NoError(err, "failed receiving transaction")

	// The approver can now inspect the transaction to ensure it is as expected.
	// Here are examples of possible checks

	// Check ACL policy
	network, ch, err := fabric.GetChannel(viewCtx, tx.Network(), tx.Channel())
	assert.NoError(err, "failed getting channel [%s]", tx.Channel())
	err = ch.ACLProvider().CheckACL(tx.SignedProposal())
	if network.ConfigService().DriverName() == fabricx.DriverName {
		assert.NoError(err, "failed checking ACL, fabric driver [%s]", network.ConfigService().DriverName())
	} else {
		// CheckACL is currently implemented only for fabricx
		assert.True(errors.Is(err, driver.ErrNotImplemented), "expected driver.ErrNotImplemented, fabric driver is [%s]", network.ConfigService().DriverName())
	}

	// Namespaces are properly populated
	namespaces, err := tx.Namespaces(viewCtx.Context())
	assert.NoError(err, "failed getting namespaces")
	assert.Equal(1, len(namespaces), "expected only one namespace")
	assert.Equal("iou", namespaces[0], "expected the [iou] namespace, got [%s]", namespaces[0])

	// Commands are properly populated
	commands, err := tx.Commands()
	assert.NoError(err, "failed getting commands")
	assert.Equal(1, commands.Count(), "expected only a single command, got [%d]", commands.Count())
	numInputs, err := tx.NumInputs(viewCtx.Context())
	assert.NoError(err, "failed getting number of inputs")
	numOutputs, err := tx.NumOutputs(viewCtx.Context())
	assert.NoError(err, "failed getting number of outputs")
	switch command := commands.At(0); command.Name {
	case "create":
		// If the create command is attached to the transaction then...

		// No inputs expected. The single output at index 0 should be an IOU state
		assert.Equal(0, numInputs, "invalid number of inputs, expected 0, was [%d]", numInputs)
		assert.Equal(1, numOutputs, "invalid number of outputs, expected 1, was [%d]", numOutputs)
		iouState := &states.IOU{}
		assert.NoError(tx.GetOutputAt(viewCtx.Context(), 0, iouState))

		assert.True(iouState.Amount >= 5, "invalid amount, expected at least 5, was [%d]", iouState.Amount)
		assert.Equal(2, iouState.Owners().Count(), "invalid state, expected 2 identities, was [%d]", iouState.Owners().Count())
		assert.False(iouState.Owners()[0].Equal(iouState.Owners()[1]), "owner identities must be different")
		assert.True(iouState.Owners().Match(command.Ids), "invalid state, it does not contain command's identities")
		assert.NoError(tx.HasBeenEndorsedBy(iouState.Owners()...), "signatures are missing")
	case "update":
		// If the update command is attached to the transaction then...

		// The single input and output should be an IOU state
		assert.Equal(1, numInputs, "invalid number of inputs, expected 1, was [%d]", numInputs)
		assert.Equal(1, numOutputs, "invalid number of outputs,  expected 1, was [%d]", numOutputs)

		inState := &states.IOU{}
		assert.NoError(tx.GetInputAt(viewCtx.Context(), 0, inState))
		outState := &states.IOU{}
		assert.NoError(tx.GetOutputAt(viewCtx.Context(), 0, outState))

		assert.Equal(inState.LinearID, outState.LinearID, "invalid state id, [%s] != [%s]", inState.LinearID, outState.LinearID)
		assert.True(outState.Amount < inState.Amount, "invalid amount, [%d] expected to be less or equal [%d]", outState.Amount, inState.Amount)
		assert.True(inState.Owners().Match(outState.Owners()), "invalid owners, input and output should have the same owners")
		assert.NoError(tx.HasBeenEndorsedBy(outState.Owners()...), "signatures are missing")
	default:
		return nil, errors.Errorf("invalid command, expected [create] or [update], was [%s]", command.Name)
	}

	// The approver is ready to send back the transaction signed
	_, err = viewCtx.RunView(state.NewEndorseView(tx))
	assert.NoError(err)

	// Check committer events
	committer := ch.Committer()
	listener := views.NewFinalityListener(tx.ID())
	assert.NoError(committer.AddFinalityListener(viewCtx.Context(), tx.ID(), listener), "failed to add committer listener")
	defer func() { _ = committer.RemoveFinalityListener(viewCtx.Context(), tx.ID(), listener) }()
	assert.Error(committer.AddFinalityListener(viewCtx.Context(), "", views.NewFinalityListener(tx.ID())), "must have failed")

	// Finally, the approver waits that the transaction completes its lifecycle
	_, err = viewCtx.RunView(state.NewFinalityWithTimeoutView(tx, 1*time.Minute))
	assert.NoError(err, "failed to run finality view")
	assert.NoError(listener.Expect(viewCtx.Context(), driver.Valid, time.Minute), "listener did not report Valid")

	// Registering a listener for a transaction that is already final must report its
	// status: see the contract in platform/fabric/driver/ledger_committer.go and issue #1714.
	postListener := views.NewFinalityListener(tx.ID())
	assert.NoError(committer.AddFinalityListener(viewCtx.Context(), tx.ID(), postListener), "failed to add committer listener")
	defer func() { _ = committer.RemoveFinalityListener(viewCtx.Context(), tx.ID(), postListener) }()
	assert.NoError(postListener.Expect(viewCtx.Context(), driver.Valid, time.Minute), "already-final listener did not report Valid")

	return nil, nil
}

type ApproverInitView struct{}

func (*ApproverInitView) Call(viewCtx view.Context) (any, error) {
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	assert.NoError(err)
	assert.NoError(ch.Committer().ProcessNamespace("iou"), "failed to setup namespace to process")
	return nil, nil
}

type ApproverInitViewFactory struct{}

func (*ApproverInitViewFactory) NewView(_ []byte) (view.View, error) {
	f := &ApproverInitView{}
	return f, nil
}
