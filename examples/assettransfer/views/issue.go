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

// Issue is the input of IssueView.
type Issue struct {
	// Asset to be issued
	Asset *states.Asset
	// Recipient is the identity of the recipient's FSC node
	Recipient view.Identity
	// Approver is the identity of the approver's FSC node
	Approver view.Identity
}

// IssueView runs on the issuer: it creates an asset owned by the recipient.
type IssueView struct {
	*Issue
}

func (f *IssueView) Call(viewCtx view.Context) (any, error) {
	// As a first step operation, the issuer contacts the recipient's FSC node
	// to request the identity to use to assign ownership of the freshly created asset.
	assetOwner, err := state.RequestRecipientIdentity(viewCtx, f.Recipient)
	if err != nil {
		return nil, errors.Wrap(err, "getting recipient identity")
	}

	// The issuer creates a new transaction
	tx, err := state.NewTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "creating transaction")
	}

	// Sets the namespace where the state should be stored
	tx.SetNamespace(states.Namespace)

	f.Asset.Owner = assetOwner
	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default network")
	}
	me := fns.IdentityProvider().DefaultIdentity()

	// Specifies the command this transaction wants to execute.
	// In particular, the issuer wants to create a new asset owned by a given recipient.
	// The approver will use this information to decide how to validate the transaction.
	if err := tx.AddCommand("issue", me, f.Asset.Owner); err != nil {
		return nil, errors.Wrap(err, "adding issue command")
	}

	// The issuer adds the asset to the transaction
	if err := tx.AddOutput(f.Asset); err != nil {
		return nil, errors.Wrap(err, "adding output")
	}

	// The issuer is ready to collect all the required signatures.
	// Namely from the issuer itself, the asset owner, and the approver. In this order.
	// All signatures are required.
	if _, err := viewCtx.RunView(state.NewCollectEndorsementsView(tx, me, f.Asset.Owner, f.Approver)); err != nil {
		return nil, errors.Wrap(err, "collecting endorsements")
	}

	// At this point the issuer can send the transaction to the ordering service and wait for finality.
	if _, err := viewCtx.RunView(state.NewOrderingAndFinalityView(tx)); err != nil {
		return nil, errors.Wrap(err, "ordering transaction")
	}

	return tx.ID(), nil
}

// IssueViewFactory creates an IssueView from a JSON-encoded Issue.
type IssueViewFactory struct{}

func (*IssueViewFactory) NewView(in []byte) (view.View, error) {
	f := &IssueView{Issue: &Issue{}}
	if err := json.Unmarshal(in, f.Issue); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
