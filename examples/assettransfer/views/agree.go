/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// AgreeToSell is the input of AgreeToSellView.
type AgreeToSell struct {
	Agreement *states.AgreementToSell

	Approver view.Identity
}

// AgreeToSellView runs on the asset owner: it records, hash-hidden, the
// owner's agreement to sell an asset at a price.
type AgreeToSellView struct {
	*AgreeToSell
}

func (a *AgreeToSellView) Call(viewCtx view.Context) (any, error) {
	// The asset owner creates a new transaction, and
	tx, err := state.NewAnonymousTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "creating transaction")
	}

	// Sets the namespace where the state should appear.
	tx.SetNamespace(states.Namespace)

	// Let's now retrieve the asset whose agreement to sell must be posted on the ledger.
	// This is needed to retrieve the identity owning that asset.
	asset := &states.Asset{ID: a.Agreement.ID}
	assetID, err := asset.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "computing the asset's linear ID")
	}
	vault, err := state.GetVault(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the vault")
	}
	if err := vault.GetState(viewCtx.Context(), states.Namespace, assetID, asset); err != nil {
		return nil, errors.Wrapf(err, "loading asset [%s]", assetID)
	}

	// Specifies the command this transaction wants to execute.
	// The approver will use this information to decide how to validate the transaction.
	if err := tx.AddCommand("agreeToSell", asset.Owner); err != nil {
		return nil, errors.Wrap(err, "adding agreeToSell command")
	}

	// Add the agreement to sell to the transaction
	a.Agreement.Owner = asset.Owner
	if err := tx.AddOutput(a.Agreement, state.WithHashHiding()); err != nil {
		return nil, errors.Wrap(err, "adding output")
	}

	// The asset owner is ready to collect all the required signatures.
	// Namely from the asset owner itself and the approver. In this order.
	// All signatures are required.
	if _, err := viewCtx.RunView(state.NewCollectEndorsementsView(tx, asset.Owner, a.Approver)); err != nil {
		return nil, errors.Wrap(err, "collecting endorsements")
	}

	// Send to the ordering service and wait for confirmation
	if _, err := viewCtx.RunView(state.NewOrderingAndFinalityView(tx)); err != nil {
		return nil, errors.Wrap(err, "ordering transaction")
	}

	return tx.ID(), nil
}

// AgreeToSellViewFactory creates an AgreeToSellView from a JSON-encoded
// AgreeToSell.
type AgreeToSellViewFactory struct{}

func (*AgreeToSellViewFactory) NewView(in []byte) (view.View, error) {
	f := &AgreeToSellView{AgreeToSell: &AgreeToSell{}}
	if err := json.Unmarshal(in, f.AgreeToSell); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// AgreeToBuy is the input of AgreeToBuyView.
type AgreeToBuy struct {
	Agreement *states.AgreementToBuy

	Approver view.Identity
}

// AgreeToBuyView runs on the buyer: it records, hash-hidden, the buyer's
// agreement to buy an asset at a price.
type AgreeToBuyView struct {
	*AgreeToBuy
}

func (a *AgreeToBuyView) Call(viewCtx view.Context) (any, error) {
	// Prepare transaction
	tx, err := state.NewAnonymousTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "creating transaction")
	}
	tx.SetNamespace(states.Namespace)

	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default network")
	}
	me := fns.IdentityProvider().DefaultIdentity()

	if err := tx.AddCommand("agreeToBuy", me); err != nil {
		return nil, errors.Wrap(err, "adding agreeToBuy command")
	}
	a.Agreement.Owner = me
	if err := tx.AddOutput(a.Agreement, state.WithHashHiding()); err != nil {
		return nil, errors.Wrap(err, "adding output")
	}

	// The buyer signs, then the approver checks and endorses.
	if _, err := viewCtx.RunView(state.NewCollectEndorsementsView(tx, me, a.Approver)); err != nil {
		return nil, errors.Wrap(err, "collecting endorsements")
	}

	// Send to the ordering service and wait for confirmation
	if _, err := viewCtx.RunView(state.NewOrderingAndFinalityView(tx)); err != nil {
		return nil, errors.Wrap(err, "ordering transaction")
	}

	return tx.ID(), nil
}

// AgreeToBuyViewFactory creates an AgreeToBuyView from a JSON-encoded
// AgreeToBuy.
type AgreeToBuyViewFactory struct{}

func (*AgreeToBuyViewFactory) NewView(in []byte) (view.View, error) {
	f := &AgreeToBuyView{AgreeToBuy: &AgreeToBuy{}}
	if err := json.Unmarshal(in, f.AgreeToBuy); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
