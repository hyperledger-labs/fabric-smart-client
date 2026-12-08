/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/chaincode"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// AgreeToSellView invokes the chaincode's AgreeToSell, passing the price as
// transient data so that it stays in the seller's private data collection.
type AgreeToSellView struct {
	*AssetPrice
}

func (a *AgreeToSellView) Call(viewCtx view.Context) (any, error) {
	assetPrice, err := a.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "marshalling asset price")
	}

	_, err = viewCtx.RunView(
		chaincode.NewInvokeView(
			Chaincode,
			"AgreeToSell",
			a.AssetID,
		).WithTransientEntry("asset_price", assetPrice).WithEndorsersFromMyOrg(),
	)
	if err != nil {
		return nil, errors.Wrap(err, "agreeing to sell")
	}
	return nil, nil
}

// AgreeToSellViewFactory creates an AgreeToSellView from a JSON-encoded
// AssetPrice.
type AgreeToSellViewFactory struct{}

func (*AgreeToSellViewFactory) NewView(in []byte) (view.View, error) {
	f := &AgreeToSellView{AssetPrice: &AssetPrice{}}
	if err := json.Unmarshal(in, f.AssetPrice); err != nil {
		return nil, errors.Wrap(err, "unmarshalling input")
	}
	return f, nil
}

// Transfer is the input of TransferView.
type Transfer struct {
	Recipient       view.Identity
	AssetProperties *AssetProperties
	AssetPrice      *AssetPrice
}

// TransferView invokes the chaincode's TransferAsset, with the price and the
// private properties as transient data and the implicit collections of both
// organizations, then broadcasts the transaction and waits until it is on the
// ledger.
type TransferView struct {
	*Transfer
}

func (a *TransferView) Call(viewCtx view.Context) (any, error) {
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default channel")
	}
	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "getting the default network")
	}

	senderMSPID, err := ch.MSPManager().GetMSPIdentifier(fns.IdentityProvider().DefaultIdentity())
	if err != nil {
		return nil, errors.Wrap(err, "getting the sender's MSP ID")
	}
	recipient, err := fns.IdentityProvider().Identity(a.Recipient.UniqueID())
	if err != nil {
		return nil, errors.Wrap(err, "resolving the recipient")
	}
	if recipient.IsNone() {
		return nil, errors.Errorf("no identity for the recipient [%s]", a.Recipient)
	}
	recipientMSPID, err := ch.MSPManager().GetMSPIdentifier(recipient)
	if err != nil {
		return nil, errors.Wrap(err, "getting the recipient's MSP ID")
	}

	assetPrice, err := a.AssetPrice.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "marshalling asset price")
	}
	assetProperties, err := a.AssetProperties.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "marshalling asset properties")
	}

	endorse, err := ch.Chaincode(Chaincode).Endorse(
		"TransferAsset",
		a.AssetProperties.ID,
		recipientMSPID,
	).WithImplicitCollections(
		senderMSPID, recipientMSPID,
	).WithTransientEntries(map[string]any{
		"asset_price":      assetPrice,
		"asset_properties": assetProperties,
	})
	if err != nil {
		return nil, errors.Wrap(err, "preparing the endorsement")
	}
	envelope, err := endorse.Call(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "collecting endorsements")
	}

	if err := fns.Ordering().Broadcast(viewCtx.Context(), envelope); err != nil {
		return nil, errors.Wrap(err, "sending to ordering")
	}

	// Wait until the transaction is on the ledger, and check that the peers
	// accepted it.
	ctx, cancel := context.WithTimeout(viewCtx.Context(), time.Minute)
	defer cancel()
	var committed *fabric.ProcessedTransaction
	err = ch.Delivery().Scan(ctx, envelope.TxID(), func(tx *fabric.ProcessedTransaction) (bool, error) {
		if tx.TxID() != envelope.TxID() {
			return false, nil
		}
		committed = tx
		return true, nil
	})
	if err != nil {
		return nil, errors.Wrapf(err, "waiting for transaction [%s]", envelope.TxID())
	}
	if committed.ValidationCode() != int32(peer.TxValidationCode_VALID) {
		return nil, errors.Errorf("transaction [%s] is invalid: %s", envelope.TxID(), peer.TxValidationCode(committed.ValidationCode()))
	}
	return nil, nil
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
