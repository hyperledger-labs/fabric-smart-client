/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// Transfer is the input of TransferView.
type Transfer struct {
	// AgreementID is the linear ID of the seller's agreement to sell.
	AgreementID string
	// AssetID is the ID of the asset to transfer.
	AssetID string
	// Recipient is the identity of the buyer's FSC node.
	Recipient view.Identity
	// Approver is the identity of the approver's FSC node.
	Approver view.Identity
}

// TransferView runs on the seller: it hands the asset to the buyer, consuming
// both agreements, once the buyer has added its agreement to buy.
type TransferView struct {
	*Transfer
}

func (f *TransferView) Call(viewCtx view.Context) (any, error) {
	assetOwner, err := state.RequestRecipientIdentity(viewCtx, f.Recipient)
	if err != nil {
		return nil, errors.Wrap(err, "getting recipient identity")
	}

	// Prepare transaction
	tx, err := state.NewAnonymousTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "creating transaction")
	}
	tx.SetNamespace(states.Namespace)

	agreementToSell := &states.AgreementToSell{}
	if err := tx.AddInputByLinearID(viewCtx.Context(), f.AgreementID, agreementToSell, state.WithCertification()); err != nil {
		return nil, errors.Wrap(err, "adding the agreement to sell as input")
	}
	asset := &states.Asset{ID: f.AssetID}
	assetID, err := asset.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "computing the asset's linear ID")
	}
	if err := tx.AddInputByLinearID(viewCtx.Context(), assetID, asset, state.WithCertification()); err != nil {
		return nil, errors.Wrap(err, "adding the asset as input")
	}
	if agreementToSell.ID != asset.ID || !agreementToSell.Owner.Equal(asset.Owner) {
		return nil, errors.Errorf("agreement [%s] does not sell asset [%s] for its owner", f.AgreementID, f.AssetID)
	}
	if err := tx.AddCommand("transfer", asset.Owner, assetOwner); err != nil {
		return nil, errors.Wrap(err, "adding transfer command")
	}
	asset.Owner = assetOwner
	if err := tx.AddOutput(viewCtx.Context(), asset); err != nil {
		return nil, errors.Wrap(err, "adding output")
	}
	if err := tx.Delete(viewCtx.Context(), agreementToSell); err != nil {
		return nil, errors.Wrap(err, "deleting the agreement to sell")
	}

	// Send tx and receive the modified transaction
	tx2, err := state.SendAndReceiveTransaction(viewCtx, tx, assetOwner)
	if err != nil {
		return nil, errors.Wrap(err, "exchanging the transaction with the buyer")
	}

	// Check that tx2 is as expected
	inputs, err := tx2.Inputs(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx2.Outputs(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "getting outputs")
	}
	if inputs.Count() != 3 || outputs.Count() != 3 || outputs.Deleted().Count() != 2 {
		return nil, errors.Errorf("expected three inputs, three outputs and two deletes, got [%d], [%d] and [%d]",
			inputs.Count(), outputs.Count(), outputs.Deleted().Count())
	}
	agreementToBuy := &states.AgreementToBuy{}
	inputState := inputs.Filter(state.InputHasIDPrefixFilter(states.TypeAssetBid)).At(0)
	if err := inputState.VerifyCertification(viewCtx.Context()); err != nil {
		return nil, errors.Wrap(err, "certifying the agreement to buy")
	}
	if err := inputState.State(viewCtx.Context(), agreementToBuy); err != nil {
		return nil, errors.Wrap(err, "unmarshalling the agreement to buy")
	}
	if err := matchAgreements(agreementToSell, agreementToBuy); err != nil {
		return nil, err
	}

	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default network")
	}
	// The seller and the buyer sign, then the approver checks and endorses.
	if _, err := viewCtx.RunView(state.NewCollectEndorsementsView(tx2, fns.IdentityProvider().DefaultIdentity(), assetOwner, f.Approver)); err != nil {
		return nil, errors.Wrap(err, "collecting endorsements")
	}

	// Send to the ordering service and wait for confirmation
	if _, err := viewCtx.RunView(state.NewOrderingAndFinalityView(tx2)); err != nil {
		return nil, errors.Wrap(err, "ordering transaction")
	}

	return tx.ID(), nil
}

// TransferViewFactory creates a TransferView from a JSON-encoded Transfer.
type TransferViewFactory struct{}

func (*TransferViewFactory) NewView(in []byte) (view.View, error) {
	f := &TransferView{Transfer: &Transfer{}}
	if err := json.Unmarshal(in, f.Transfer); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// TransferResponderView runs on the buyer: it checks the transfer, adds and
// deletes its own agreement to buy, which must match the agreement to sell,
// and endorses the result.
type TransferResponderView struct{}

func (*TransferResponderView) Call(viewCtx view.Context) (any, error) {
	// First, respond to a request for an identity
	id, err := state.RespondRequestRecipientIdentity(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "responding to the identity request")
	}

	// Expect a state transaction
	tx, err := state.ReceiveTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "receiving transaction")
	}

	// The buyer can now inspect the transaction to ensure it is as expected.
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
	if command := commands.At(0); command.Name != "transfer" {
		return nil, errors.Errorf("invalid command, expected [transfer], was [%s]", command.Name)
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
	if inputs.Count() != 2 || outputs.Count() != 2 || outputs.Deleted().Count() != 1 {
		return nil, errors.Errorf("expected two inputs, two outputs and one delete, got [%d], [%d] and [%d]",
			inputs.Count(), outputs.Count(), outputs.Deleted().Count())
	}

	agreementToSell := &states.AgreementToSell{}
	inputState := inputs.Filter(state.InputHasIDPrefixFilter(states.TypeAssetForSale)).At(0)
	if err := inputState.VerifyCertification(viewCtx.Context()); err != nil {
		return nil, errors.Wrap(err, "certifying the agreement to sell")
	}
	if err := inputState.State(viewCtx.Context(), agreementToSell); err != nil {
		return nil, errors.Wrap(err, "unmarshalling the agreement to sell")
	}

	assetIn := &states.Asset{}
	inputState = inputs.Filter(state.InputHasIDPrefixFilter(states.TypeAsset)).At(0)
	if err := inputState.VerifyCertification(viewCtx.Context()); err != nil {
		return nil, errors.Wrap(err, "certifying the input asset")
	}
	if err := inputState.State(viewCtx.Context(), assetIn); err != nil {
		return nil, errors.Wrap(err, "unmarshalling the input asset")
	}
	if agreementToSell.ID != assetIn.ID || !agreementToSell.Owner.Equal(assetIn.Owner) {
		return nil, errors.Errorf("expected the agreement to sell asset [%s] for its owner", assetIn.ID)
	}

	assetOut := &states.Asset{}
	if err := outputs.Written().At(0).State(viewCtx.Context(), assetOut); err != nil {
		return nil, errors.Wrap(err, "unmarshalling the output asset")
	}
	if !assetOut.Owner.Equal(id) {
		return nil, errors.Errorf("expected me to be the owner, got [%s]", assetOut.Owner)
	}
	if !bytes.Equal(assetIn.PrivateProperties, assetOut.PrivateProperties) {
		return nil, errors.New("expected the transfer to keep the asset's private properties")
	}

	// Add the agreement to buy as input and delete it. Its price must match the
	// price of the agreement to sell.
	agreementToBuy := &states.AgreementToBuy{
		TradeID: agreementToSell.TradeID,
		ID:      agreementToSell.ID,
	}
	agreementToBuyID, err := agreementToBuy.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "computing the agreement to buy's linear ID")
	}
	if err := tx.AddInputByLinearID(viewCtx.Context(), agreementToBuyID, agreementToBuy, state.WithCertification()); err != nil {
		return nil, errors.Wrap(err, "adding the agreement to buy as input")
	}
	if err := matchAgreements(agreementToSell, agreementToBuy); err != nil {
		return nil, err
	}
	if err := tx.Delete(viewCtx.Context(), agreementToBuy); err != nil {
		return nil, errors.Wrap(err, "deleting the agreement to buy")
	}

	tx2, err := state.SendBackAndReceiveTransaction(viewCtx, tx)
	if err != nil {
		return nil, errors.Wrap(err, "exchanging the transaction with the seller")
	}
	// Endorse only the transaction checked above: the seller may add
	// signatures, not change the reads and writes.
	if err := sameRWSet(viewCtx.Context(), tx, tx2); err != nil {
		return nil, err
	}

	// The buyer is ready to send back the transaction signed
	if _, err := viewCtx.RunView(state.NewEndorseView(tx2)); err != nil {
		return nil, errors.Wrap(err, "endorsing transaction")
	}

	// Finally, the buyer waits until the transaction is final
	return viewCtx.RunView(state.NewFinalityView(tx2))
}

// matchAgreements checks that an agreement to buy names the asset, the trade
// and the price of the agreement to sell.
func matchAgreements(sell *states.AgreementToSell, buy *states.AgreementToBuy) error {
	if buy.ID != sell.ID || buy.TradeID != sell.TradeID {
		return errors.Errorf("expected the agreements to name the same asset and trade, got [%s:%s] and [%s:%s]",
			buy.ID, buy.TradeID, sell.ID, sell.TradeID)
	}
	if buy.Price != sell.Price {
		return errors.Errorf("expected the buy price [%d] to match the sell price [%d]", buy.Price, sell.Price)
	}
	return nil
}

// sameRWSet checks that got reads and writes in the namespace what want does.
func sameRWSet(ctx context.Context, want, got *state.Transaction) error {
	wantRWS, err := want.Transaction.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "getting the checked read-write set")
	}
	gotRWS, err := got.Transaction.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "getting the returned read-write set")
	}
	return errors.Wrap(wantRWS.Equals(gotRWS, states.Namespace), "expected the transaction to keep the checked reads and writes")
}
