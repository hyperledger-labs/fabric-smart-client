/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package states holds the states the asset transfer views write to the
// ledger.
package states

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// Namespace is the ledger namespace the views write the states to.
const Namespace = "asset_transfer"

// The key prefixes of the states, which keep an asset and its agreements
// apart in the namespace.
const (
	TypeAsset        = "A"
	TypeAssetForSale = "S"
	TypeAssetBid     = "B"
)

// AgreementToSell is the owner's agreement to sell an asset at a price. The
// views write it hash-hidden.
type AgreementToSell struct {
	TradeID string        `json:"trade_id"`
	ID      string        `json:"asset_id"`
	Price   int           `json:"price"`
	Owner   view.Identity `json:"owner"`
}

// GetLinearID returns the key of the agreement to sell the asset ID.
func (a *AgreementToSell) GetLinearID() (string, error) {
	return rwset.CreateCompositeKey(TypeAssetForSale, []string{a.ID})
}

// Owners returns the owner of the asset.
func (a *AgreementToSell) Owners() state.Identities {
	return []view.Identity{a.Owner}
}

// AgreementToBuy is the buyer's agreement to buy an asset at a price. The
// views write it hash-hidden.
type AgreementToBuy struct {
	TradeID string        `json:"trade_id"`
	ID      string        `json:"asset_id"`
	Price   int           `json:"price"`
	Owner   view.Identity `json:"owner"`
}

// GetLinearID returns the key of the agreement to buy the asset ID.
func (a *AgreementToBuy) GetLinearID() (string, error) {
	return rwset.CreateCompositeKey(TypeAssetBid, []string{a.ID})
}

// Owners returns the buyer.
func (a *AgreementToBuy) Owners() state.Identities {
	return []view.Identity{a.Owner}
}

// Asset is an asset with a public description. Its private properties go on
// the ledger as a hash only (state:"hash"); the parties to a transaction
// exchange the preimage.
type Asset struct {
	ObjectType        string        `json:"objectType"`
	ID                string        `json:"assetID"`
	Owner             view.Identity `json:"owner"`
	PublicDescription string        `json:"publicDescription"`
	PrivateProperties []byte        `state:"hash" json:"privateProperties"`
}

// GetLinearID returns the key of the asset ID.
func (a *Asset) GetLinearID() (string, error) {
	return rwset.CreateCompositeKey(TypeAsset, []string{a.ID})
}

// Owners returns the owner of the asset.
func (a *Asset) Owners() state.Identities {
	return []view.Identity{a.Owner}
}
