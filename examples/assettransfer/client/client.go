/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package client calls the asset transfer views on an FSC node.
package client

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/states"
	"github.com/hyperledger-labs/fabric-smart-client/examples/assettransfer/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ViewClient calls a view on an FSC node.
type ViewClient interface {
	CallView(ctx context.Context, fid string, in []byte) (any, error)
}

// Client calls the views of the view version on one FSC node.
type Client struct {
	id       view.Identity
	c        ViewClient
	approver view.Identity
}

// New returns a Client that calls views through c as the node with identity
// id, naming approver as the approver of every transaction.
func New(c ViewClient, id, approver view.Identity) *Client {
	return &Client{c: c, id: id, approver: approver}
}

// Identity returns the identity of the client's node.
func (c *Client) Identity() view.Identity {
	return c.id
}

// Issue issues asset to the node whose identity is asset.Owner and returns the
// transaction ID.
func (c *Client) Issue(asset *states.Asset) (string, error) {
	txID := ""
	err := c.call("issue", &views.Issue{
		Asset:     asset,
		Recipient: asset.Owner,
		Approver:  c.approver,
	}, &txID)
	return txID, err
}

// AgreeToSell records the agreement to sell and returns its linear ID.
func (c *Client) AgreeToSell(agreement *states.AgreementToSell) (string, error) {
	if err := c.call("agreeToSell", &views.AgreeToSell{Agreement: agreement, Approver: c.approver}, nil); err != nil {
		return "", err
	}
	return agreement.GetLinearID()
}

// AgreeToBuy records the agreement to buy and returns its linear ID.
func (c *Client) AgreeToBuy(agreement *states.AgreementToBuy) (string, error) {
	if err := c.call("agreeToBuy", &views.AgreeToBuy{Agreement: agreement, Approver: c.approver}, nil); err != nil {
		return "", err
	}
	return agreement.GetLinearID()
}

// Transfer transfers the asset to the node with identity recipient, under the
// agreement to sell agreementID.
func (c *Client) Transfer(assetID, agreementID string, recipient view.Identity) error {
	return c.call("transfer", &views.Transfer{
		AssetID:     assetID,
		AgreementID: agreementID,
		Recipient:   recipient,
		Approver:    c.approver,
	}, nil)
}

// ReadAsset reads the asset id from the node's vault.
func (c *Client) ReadAsset(id string) (*views.AssetInfo, error) {
	info := &views.AssetInfo{}
	if err := c.call("readAsset", &views.ReadAsset{ID: id}, info); err != nil {
		return nil, err
	}
	return info, nil
}

// IsTxFinal waits until the transaction id is final.
func (c *Client) IsTxFinal(id string) error {
	return c.call("finality", &views.Finality{TxID: id}, nil)
}

// call calls the view fid with in as JSON input, and decodes the view's JSON
// result into out, unless out is nil.
func (c *Client) call(fid string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return errors.Wrapf(err, "marshalling the input of [%s]", fid)
	}
	res, err := c.c.CallView(context.Background(), fid, raw)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	b, ok := res.([]byte)
	if !ok {
		return errors.Errorf("expected [%s] to return bytes, got [%T]", fid, res)
	}
	return errors.Wrapf(json.Unmarshal(b, out), "unmarshalling the result of [%s]", fid)
}
