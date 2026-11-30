/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import (
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// AgreeToBuyView invokes the chaincode's AgreeToBuy, passing the price as
// transient data so that it stays in the buyer's private data collection.
type AgreeToBuyView struct {
	*AssetPrice
}

func (a *AgreeToBuyView) Call(viewCtx view.Context) (any, error) {
	assetPrice, err := a.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "marshalling asset price")
	}

	_, err = viewCtx.RunView(
		chaincode.NewInvokeView(
			Chaincode,
			"AgreeToBuy",
			a.AssetID,
		).WithTransientEntry("asset_price", assetPrice).WithEndorsersFromMyOrg(),
	)
	if err != nil {
		return nil, errors.Wrap(err, "agreeing to buy")
	}
	return nil, nil
}

// AgreeToBuyViewFactory creates an AgreeToBuyView from a JSON-encoded
// AssetPrice.
type AgreeToBuyViewFactory struct{}

func (*AgreeToBuyViewFactory) NewView(in []byte) (view.View, error) {
	f := &AgreeToBuyView{AssetPrice: &AssetPrice{}}
	if err := json.Unmarshal(in, f.AssetPrice); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}
