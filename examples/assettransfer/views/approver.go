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
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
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
	namespaces, err := tx.Namespaces(viewCtx.Context())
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
		err = checkIssue(viewCtx.Context(), tx, cmd)
	case "agreeToSell":
		agreement := &states.AgreementToSell{}
		if err = checkAgreement(viewCtx.Context(), tx, cmd, 1, agreement); err == nil {
			err = checkSeller(viewCtx.Context(), tx, agreement)
		}
	case "agreeToBuy":
		err = checkAgreement(viewCtx.Context(), tx, cmd, 0, &states.AgreementToBuy{})
	case "transfer":
		err = checkTransfer(viewCtx.Context(), tx, cmd)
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

// checkIssue checks that an issue creates one asset under a key that does not
// exist yet, signed by the issuer and by the new owner.
func checkIssue(ctx context.Context, tx *state.Transaction, cmd *state.Command) error {
	inputs, err := tx.Inputs(ctx)
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs(ctx)
	if err != nil {
		return errors.Wrap(err, "getting outputs")
	}
	if outputs.Count() != 1 || !inputs.IDs().Match(outputs.IDs()) {
		return errors.Errorf("expected one output and a read of its key, got [%d] outputs and [%d] reads", outputs.Count(), inputs.Count())
	}
	if err := readsAbsent(ctx, tx, string(outputs.At(0).ID())); err != nil {
		return err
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
	if err := outputs.At(0).State(ctx, asset); err != nil {
		return errors.Wrap(err, "unmarshalling asset")
	}
	if !cmd.Ids.Contain(asset.Owner) {
		return errors.New("expected the asset owner to be one of the command signers")
	}
	return checkKey(outputs.At(0).ID(), asset)
}

// checkKey checks that s is stored under the key its ID derives, so that a
// state cannot sit under another state's key.
func checkKey(key state.ID, s interface{ GetLinearID() (string, error) }) error {
	want, err := s.GetLinearID()
	if err != nil {
		return errors.Wrap(err, "computing the linear ID")
	}
	if string(key) != want {
		return errors.Errorf("expected the key [%s], got [%s]", want, key)
	}
	return nil
}

// agreement is an AgreementToSell or an AgreementToBuy.
type agreement interface {
	GetLinearID() (string, error)
	Owners() state.Identities
}

// checkAgreement checks that an agreement to sell or to buy creates one
// agreement, under the key of its type and asset, signed by its owner, and
// that the transaction has numReads reads.
func checkAgreement(ctx context.Context, tx *state.Transaction, cmd *state.Command, numReads int, a agreement) error {
	inputs, err := tx.Inputs(ctx)
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs(ctx)
	if err != nil {
		return errors.Wrap(err, "getting outputs")
	}
	if inputs.Count() != numReads || outputs.Count() != 1 {
		return errors.Errorf("expected [%d] reads and one output, got [%d] and [%d]", numReads, inputs.Count(), outputs.Count())
	}
	if cmd.Ids.Count() != 1 {
		return errors.Errorf("expected one identity, got [%d]", cmd.Ids.Count())
	}
	if err := tx.HasBeenEndorsedBy(cmd.Ids[0]); err != nil {
		return errors.Wrap(err, "expected a valid signature")
	}
	if err := outputs.At(0).State(ctx, a); err != nil {
		return errors.Wrap(err, "unmarshalling agreement")
	}
	if err := checkKey(outputs.At(0).ID(), a); err != nil {
		return err
	}
	if !cmd.Ids.Contain(a.Owners()[0]) {
		return errors.New("expected the agreement owner to be the command signer")
	}
	return nil
}

// readsAbsent checks that tx reads key at no version, as a key that does not
// exist. The ledger rejects tx if the key exists when tx commits, so tx cannot
// write over a state, not even one written after the approver checked.
func readsAbsent(ctx context.Context, tx *state.Transaction, key string) error {
	rws, err := tx.Namespace.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "getting the read-write set")
	}
	version, err := rws.GetReadVersion(states.Namespace, key)
	if err != nil {
		return errors.Wrapf(err, "expected a read of key [%s]", key)
	}
	// A read of a missing key has no version on Chaguar. On Fabric it has
	// block 0, transaction 0, where the genesis block leaves no state.
	if len(version) != 0 && !bytes.Equal(version, make([]byte, 8)) {
		return errors.Errorf("expected key [%s] to be absent, it already exists", key)
	}
	return nil
}

// checkSeller checks that the owner of the agreement to sell owns the asset.
// The seller builds the transaction, so the approver takes the owner from its
// own vault: GetState on the transaction's read-write set reads the asset from
// the vault, and fails unless the transaction reads it at the version the vault
// holds. The ledger then rejects the agreement if the asset changes hands
// before it commits. If the approver's vault lags, the seller retries.
func checkSeller(ctx context.Context, tx *state.Transaction, a *states.AgreementToSell) error {
	key, err := (&states.Asset{ID: a.ID}).GetLinearID()
	if err != nil {
		return errors.Wrap(err, "computing the asset's linear ID")
	}
	rws, err := tx.Namespace.RWSet(ctx)
	if err != nil {
		return errors.Wrap(err, "getting the read-write set")
	}
	if _, err := rws.GetReadVersion(states.Namespace, key); err != nil {
		return errors.Wrapf(err, "expected a read of asset [%s]", a.ID)
	}
	raw, err := rws.GetState(ctx, states.Namespace, key)
	if err != nil {
		return errors.Wrapf(err, "reading asset [%s]", a.ID)
	}
	if len(raw) == 0 {
		return errors.Errorf("asset [%s] not found", a.ID)
	}
	asset := &states.Asset{}
	if err := json.Unmarshal(raw, asset); err != nil {
		return errors.Wrapf(err, "unmarshalling asset [%s]", a.ID)
	}
	if !asset.Owner.Equal(a.Owner) {
		return errors.Errorf("expected the owner of asset [%s] to agree to sell it", a.ID)
	}
	return nil
}

// checkTransfer checks that a transfer consumes both agreements, hands the
// asset to a new owner, and is signed by the old and the new owner.
func checkTransfer(ctx context.Context, tx *state.Transaction, cmd *state.Command) error {
	inputs, err := tx.Inputs(ctx)
	if err != nil {
		return errors.Wrap(err, "getting inputs")
	}
	outputs, err := tx.Outputs(ctx)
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
	if err := inputs.Filter(state.InputHasIDPrefixFilter(states.TypeAsset)).At(0).State(ctx, assetIn); err != nil {
		return errors.Wrap(err, "unmarshalling input asset")
	}
	assetOut := &states.Asset{}
	if err := outputs.Written().At(0).State(ctx, assetOut); err != nil {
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
