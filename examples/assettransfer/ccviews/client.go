/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import (
	"context"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ViewClient calls a view on an FSC node.
type ViewClient interface {
	CallView(ctx context.Context, fid string, in []byte) (any, error)
}

// Client calls the chaincode version's views on one FSC node.
type Client struct {
	id view.Identity
	c  ViewClient
}

// NewClient returns a Client that calls views through c as the node with identity id.
func NewClient(c ViewClient, id view.Identity) *Client {
	return &Client{c: c, id: id}
}

// Identity returns the identity of the client's node.
func (c *Client) Identity() view.Identity {
	return c.id
}

// CreateAsset creates an asset with the private properties ap.
func (c *Client) CreateAsset(ap *AssetProperties, publicDescription string) error {
	return c.call("CreateAsset", &CreateAsset{AssetProperties: ap, PublicDescription: publicDescription}, nil)
}

// ReadAssetPrivateProperties reads the private properties of the asset id.
func (c *Client) ReadAssetPrivateProperties(id string) (*AssetProperties, error) {
	ap := &AssetProperties{}
	if err := c.call("ReadAssetPrivateProperties", &ReadAssetPrivateProperties{ID: id}, ap); err != nil {
		return nil, err
	}
	return ap, nil
}

// ReadAsset reads the public part of the asset id.
func (c *Client) ReadAsset(id string) (*Asset, error) {
	asset := &Asset{}
	if err := c.call("ReadAsset", &ReadAsset{ID: id}, asset); err != nil {
		return nil, err
	}
	return asset, nil
}

// ChangePublicDescription changes the public description of the asset id.
func (c *Client) ChangePublicDescription(id, publicDescription string) error {
	return c.call("ChangePublicDescription", &ChangePublicDescription{ID: id, PublicDescription: publicDescription}, nil)
}

// AgreeToSell records the caller's price for selling an asset.
func (c *Client) AgreeToSell(assetPrice *AssetPrice) error {
	return c.call("AgreeToSell", assetPrice, nil)
}

// AgreeToBuy records the caller's price for buying an asset.
func (c *Client) AgreeToBuy(assetPrice *AssetPrice) error {
	return c.call("AgreeToBuy", assetPrice, nil)
}

// Transfer transfers the asset to the organization of recipient at the agreed
// price.
func (c *Client) Transfer(assetProperties *AssetProperties, assetPrice *AssetPrice, recipient view.Identity) error {
	return c.call("Transfer", &Transfer{
		Recipient:       recipient,
		AssetProperties: assetProperties,
		AssetPrice:      assetPrice,
	}, nil)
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
