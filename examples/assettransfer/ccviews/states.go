/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package ccviews

import "encoding/json"

// Chaincode is the name of the asset transfer chaincode, which is also the
// name of its namespace.
const Chaincode = "asset_transfer"

// Asset is the public part of an asset, as the chaincode's ReadAsset returns
// it. ObjectType tells the chaincode's object types apart in the namespace.
type Asset struct {
	ObjectType        string `json:"objectType"`
	ID                string `json:"assetID"`
	OwnerOrg          string `json:"ownerOrg"`
	PublicDescription string `json:"publicDescription"`
}

// AssetProperties are an asset's private properties, which the chaincode keeps
// in the owner's implicit collection. Salt keeps their hash from being
// guessed.
type AssetProperties struct {
	ObjectType string `json:"objectType"`
	ID         string `json:"assetID"`
	Color      string `json:"color"`
	Size       int    `json:"size"`
	Salt       []byte `json:"salt"`
}

// Bytes returns the JSON encoding the chaincode hashes.
func (ap *AssetProperties) Bytes() ([]byte, error) {
	return json.Marshal(ap)
}

// AssetPrice is an agreement to sell or to buy an asset at a price in a trade.
type AssetPrice struct {
	AssetID string `json:"asset_id"`
	TradeID string `json:"trade_id"`
	Price   uint64 `json:"price"`
}

// Bytes returns the JSON encoding the chaincode hashes.
func (ap *AssetPrice) Bytes() ([]byte, error) {
	return json.Marshal(ap)
}
