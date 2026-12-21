/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// NewCollectEndorsementsView returns a view that endorses tx with each passed party in
// turn: locally for an identity of this node, otherwise by sending the marshalled
// transaction to the party and waiting for a response with its endorsement or an error.
//
// It reuses a session the initiator view opened to a party earlier. The errors a caller can
// match with errors.Is, such as session.ErrDraining when a party drains, are those of
// [endorser.NewCollectEndorsementsView].
func NewCollectEndorsementsView(tx *Transaction, parties ...view.Identity) view.View {
	return endorser.NewCollectEndorsementsView(tx.tx, parties...)
}

// NewEndorseView returns a view that endorses tx with each passed identity, or with the
// default identity if none is passed, stores tx in the vault, and sends the proposal
// responses back on the context's session, as [endorser.NewEndorseView] does.
func NewEndorseView(tx *Transaction, ids ...view.Identity) view.View {
	return endorser.NewEndorseView(tx.tx, ids...)
}
