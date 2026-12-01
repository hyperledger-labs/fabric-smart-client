/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ApproverView runs on the approver, the only endorser of the namespace: it
// checks each transaction against the rules of its command and endorses it.
type ApproverView struct{}

func (*ApproverView) Call(viewCtx view.Context) (any, error) {
	// The initiator's CollectEndorsementsView sends the assembled transaction to
	// the approver, which waits for it.
	tx, err := state.ReceiveTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "receiving transaction")
	}

	// The approver can now inspect the transaction to ensure it is as expected.
	// The checks below are examples of what a party can verify.

	// Namespaces are properly populated
	namespaces, err := tx.Namespaces()
	if err != nil {
		return nil, errors.Wrap(err, "getting namespaces")
	}
	if namespaces.Count() != 1 || namespaces.At(0) != states.Namespace {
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

	cmd := commands.At(0)
	switch cmd.Name {
	case "issue":
		err = checkIssue(tx, cmd)
	case "agreeToSell":
		err = checkAgreement(tx, cmd, states.TypeAssetForSale, &states.AgreementToSell{})
	case "agreeToBuy":
		err = checkAgreement(tx, cmd, states.TypeAssetBid, &states.AgreementToBuy{})
	case "transfer":
		err = checkTransfer(tx, cmd)
	default:
		err = errors.Errorf("expected a valid command, got [%s]", cmd.Name)
	}
	if err != nil {
		return nil, errors.Wrapf(err, "checking [%s]", cmd.Name)
	}

	// The approver is ready to send back the transaction signed
	if _, err := viewCtx.RunView(state.NewEndorseView(tx)); err != nil {
		return nil, errors.Wrap(err, "endorsing transaction")
	}

	// Finally, the approver waits until the transaction is final
	return viewCtx.RunView(state.NewFinalityView(tx))
}

// checkIssue checks that an issue creates one asset, signed by the issuer and
// by the new owner.
func checkIssue(tx *state.Transaction, cmd *state.Command) error {
	inputs, err := tx.Inputs()
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs()
	if err != nil {
		return errors.Wrap(err, "getting outputs")
	}
	if inputs.Count() != 0 || outputs.Count() != 1 {
		return errors.Errorf("expected zero inputs and one output, got [%d] and [%d]", inputs.Count(), outputs.Count())
	}
	if cmd.Ids.Count() != 2 {
		return errors.Errorf("expected two identities, got [%d]", cmd.Ids.Count())
	}
	if cmd.Ids[0].Equal(cmd.Ids[1]) {
		return errors.New("expected the issuer and the owner to be different identities")
	}
	if err := tx.HasBeenEndorsedBy(cmd.Ids...); err != nil {
		return errors.Wrap(err, "expected two valid signatures")
	}
	asset := &states.Asset{}
	if err := outputs.At(0).State(asset); err != nil {
		return errors.Wrap(err, "unmarshalling asset")
	}
	if !cmd.Ids.Contain(asset.Owner) {
		return errors.New("expected the asset owner to be one of the command signers")
	}
	return nil
}

// agreement is an AgreementToSell or an AgreementToBuy.
type agreement interface {
	Owners() state.Identities
}

// checkAgreement checks that an agreement to sell or to buy creates one
// agreement, with the key prefix of its type, signed by its owner.
func checkAgreement(tx *state.Transaction, cmd *state.Command, prefix string, a agreement) error {
	inputs, err := tx.Inputs()
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs()
	if err != nil {
		return errors.Wrap(err, "getting outputs")
	}
	if inputs.Count() != 0 || outputs.Count() != 1 {
		return errors.Errorf("expected zero inputs and one output, got [%d] and [%d]", inputs.Count(), outputs.Count())
	}
	if cmd.Ids.Count() != 1 {
		return errors.Errorf("expected one identity, got [%d]", cmd.Ids.Count())
	}
	if err := tx.HasBeenEndorsedBy(cmd.Ids[0]); err != nil {
		return errors.Wrap(err, "expected a valid signature")
	}
	if !outputs.At(0).ID().HasPrefix(prefix) {
		return errors.Errorf("expected an output with the prefix [%s]", prefix)
	}
	if err := outputs.At(0).State(a); err != nil {
		return errors.Wrap(err, "unmarshalling agreement")
	}
	if !cmd.Ids.Contain(a.Owners()[0]) {
		return errors.New("expected the agreement owner to be the command signer")
	}
	return nil
}

// checkTransfer checks that a transfer consumes both agreements, hands the
// asset to a new owner, and is signed by the old and the new owner.
func checkTransfer(tx *state.Transaction, cmd *state.Command) error {
	inputs, err := tx.Inputs()
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs()
	if err != nil {
		return errors.Wrap(err, "getting outputs")
	}
	if inputs.Count() != 3 || outputs.Count() != 3 || outputs.Deleted().Count() != 2 {
		return errors.Errorf("expected three inputs, three outputs and two deletes, got [%d], [%d] and [%d]",
			inputs.Count(), outputs.Count(), outputs.Deleted().Count())
	}
	if !outputs.IDs().Match(inputs.IDs()) {
		return errors.New("expected the outputs to have the keys of the inputs")
	}
	assetIn := &states.Asset{}
	if err := inputs.Filter(state.InputHasIDPrefixFilter(states.TypeAsset)).At(0).State(assetIn); err != nil {
		return errors.Wrap(err, "unmarshalling input asset")
	}
	assetOut := &states.Asset{}
	if err := outputs.Written().At(0).State(assetOut); err != nil {
		return errors.Wrap(err, "unmarshalling output asset")
	}
	// The agreements are hash-hidden, but their keys name the asset: the
	// transfer must consume the two agreements of the asset it moves.
	for _, a := range []interface{ GetLinearID() (string, error) }{
		&states.AgreementToSell{ID: assetIn.ID},
		&states.AgreementToBuy{ID: assetIn.ID},
	} {
		key, err := a.GetLinearID()
		if err != nil {
			return errors.Wrap(err, "computing an agreement's linear ID")
		}
		if inputs.IDs().Filter(func(id state.ID) bool { return string(id) == key }).Count() != 1 {
			return errors.Errorf("expected the transfer to consume the agreement [%s] of asset [%s]", key, assetIn.ID)
		}
	}
	if cmd.Ids.Count() != 2 {
		return errors.Errorf("expected two identities, got [%d]", cmd.Ids.Count())
	}
	if err := tx.HasBeenEndorsedBy(cmd.Ids...); err != nil {
		return errors.Wrap(err, "expected two valid signatures")
	}
	if !cmd.Ids.Match(state.Identities{assetIn.Owner, assetOut.Owner}) {
		return errors.New("expected the old and the new owner to sign")
	}
	return nil
}
