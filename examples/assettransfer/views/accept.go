/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// AcceptAssetView runs on the recipient of an issue: it hands out the
// identity that will own the asset, checks the transaction and endorses it.
type AcceptAssetView struct{}

func (*AcceptAssetView) Call(viewCtx view.Context) (any, error) {
	// First, the owner answers the issuer's request for a recipient identity.
	id, err := state.RespondRequestRecipientIdentity(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "responding to the identity request")
	}

	// The issuer's CollectEndorsementsView sends the assembled transaction to
	// the owner, which waits for it.
	tx, err := state.ReceiveTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "receiving transaction")
	}

	// The owner can now inspect the transaction to ensure it is as expected.
	// The checks below are examples of what a party can verify.

	// Namespaces are properly populated
	namespaces, err := tx.Namespaces(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "getting namespaces")
	}
	if len(namespaces) != 1 || namespaces[0] != states.Namespace {
		return nil, errors.Errorf("expected the namespace [%s] only, got %v", states.Namespace, namespaces)
	}

	// Commands are properly populated
	commands, err := tx.Commands()
	if err != nil {
		return nil, errors.Wrap(err, "getting commands")
	}
	if commands.Count() != 1 {
		return nil, errors.Errorf("expected one command, got [%d]", commands.Count())
	}
	if command := commands.At(0); command.Name != "issue" {
		return nil, errors.Errorf("invalid command, expected [issue], was [%s]", command.Name)
	}

	// Check that the transaction is as expected
	inputs, err := tx.Inputs(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "getting outputs")
	}
	// The issue reads the asset's key, which the approver checks is absent.
	if outputs.Count() != 1 || !inputs.IDs().Match(outputs.IDs()) {
		return nil, errors.Errorf("expected one output and a read of its key, got [%d] outputs and [%d] reads", outputs.Count(), inputs.Count())
	}
	asset := &states.Asset{}
	if err := outputs.At(0).State(viewCtx.Context(), asset); err != nil {
		return nil, errors.Wrap(err, "unmarshalling asset")
	}
	if !asset.Owner.Equal(id) {
		return nil, errors.Errorf("expected me to be the owner, got [%s]", asset.Owner)
	}

	// The owner is ready to send back the transaction signed
	if _, err := viewCtx.RunView(state.NewEndorseView(tx)); err != nil {
		return nil, errors.Wrap(err, "endorsing transaction")
	}

	// Finally, the owner waits until the transaction is final
	return viewCtx.RunView(state.NewFinalityView(tx))
}
