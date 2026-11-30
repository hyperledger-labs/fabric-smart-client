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

// ReadAsset is the input of ReadAssetView.
type ReadAsset struct {
	// ID is the ID of the asset to read.
	ID string
}

// AssetInfo is what ReadAssetView returns.
type AssetInfo struct {
	// Asset is the committed asset. PrivateProperties holds the hash the
	// ledger stores, not the value.
	Asset *states.Asset
	// Mine tells whether the asset's owner is an identity of this node.
	Mine bool
}

// ReadAssetView reads an asset from the node's vault and tells whether the
// node owns it.
type ReadAssetView struct {
	*ReadAsset
}

func (r *ReadAssetView) Call(viewCtx view.Context) (any, error) {
	asset := &states.Asset{ID: r.ID}
	assetID, err := asset.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "computing the asset's linear ID")
	}
	vault, err := state.GetVault(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the vault")
	}
	if err := vault.GetState(viewCtx.Context(), states.Namespace, assetID, asset); err != nil {
		return nil, errors.Wrapf(err, "loading asset [%s]", r.ID)
	}
	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default network")
	}
	return &AssetInfo{
		Asset: asset,
		Mine:  fns.LocalMembership().IsMe(viewCtx.Context(), asset.Owner),
	}, nil
}

// ReadAssetViewFactory creates a ReadAssetView from a JSON-encoded ReadAsset.
type ReadAssetViewFactory struct{}

func (*ReadAssetViewFactory) NewView(in []byte) (view.View, error) {
	f := &ReadAssetView{ReadAsset: &ReadAsset{}}
	if err := json.Unmarshal(in, f.ReadAsset); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
