/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/auction/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// The auction rules. They are plain functions, so every party applies the
// same rules and they are unit tested without a network.

// Commitment returns the value state.WithHashHiding writes on the ledger for
// bid: the SHA-256 digest of its JSON encoding.
func Commitment(bid *states.Bid) ([]byte, error) {
	raw, err := json.Marshal(bid)
	if err != nil {
		return nil, errors.Wrap(err, "failed encoding bid")
	}
	digest := sha256.Sum256(raw)
	return digest[:], nil
}

// CheckCommitment returns an error unless written, the value on the ledger, is
// the commitment of bid. The state service does not check that a preimage
// carried in transient data matches the digest it writes, so the house checks
// it before endorsing a bid. The same holds for every state the service reads
// from a received transaction: tx.GetInputAt and tx.GetOutputAt take a value
// from the sender's transient data when it is there, so check what they return
// or read the state from the vault.
func CheckCommitment(written []byte, bid *states.Bid) error {
	expected, err := Commitment(bid)
	if err != nil {
		return err
	}
	if !bytes.Equal(written, expected) {
		return errors.Errorf("bid [%s] does not match its commitment", bid.ID)
	}
	return nil
}

// Winner returns the highest bid; between equal prices the smallest bid ID
// wins. The choice is deterministic, so each bidder can check it against its
// own bid. It is not fair: a bid's ID is its transaction's ID, which the bidder
// chooses on Chaguar, so a bidder can make sure it wins a tie. It returns nil
// for no bids.
func Winner(bids []*states.Bid) *states.Bid {
	var winner *states.Bid
	for _, b := range bids {
		if winner == nil || b.Price > winner.Price || (b.Price == winner.Price && b.ID < winner.ID) {
			winner = b
		}
	}
	return winner
}

// CheckBidKey returns an error unless the bid's ID is the ID of the transaction
// that writes it, and key is the bid's key, states.BidKey of its auction and
// its ID. A bid's key never equals an auction's, so a bid cannot be written
// over an auction even though the bidder chooses its transaction's ID.
func CheckBidKey(key, txID string, bid *states.Bid) error {
	if bid.ID != txID {
		return errors.Errorf("bid [%s] must have the ID of its transaction [%s]", bid.ID, txID)
	}
	expected, err := states.BidKey(bid.AuctionID, bid.ID)
	if err != nil {
		return errors.Wrapf(err, "failed building the key of bid [%s]", bid.ID)
	}
	if key != expected {
		return errors.Errorf("bid [%s] is not written under its own key", bid.ID)
	}
	return nil
}

// Outcome is what a bidder learns by auditing an auction.
type Outcome string

const (
	// NotEnded means the auction has no winner yet.
	NotEnded Outcome = "not-ended"
	// Won means the bidder's own bid won.
	Won Outcome = "won"
	// Lost means the revealed bid matches its commitment and beats the bidder's.
	Lost Outcome = "lost"
	// HouseMisbehaved means the revealed bid does not match its commitment, is
	// not this auction's or not the named winner's, the bidder's own commitment
	// is gone from the ledger, or the bidder's own bid should have won.
	HouseMisbehaved Outcome = "house-misbehaved"
)

// Audit checks auction from the point of view of the bidder that placed own.
// committed is the value the ledger holds under the winning bid's key,
// ownCommitted the value it holds under own's key.
func Audit(auction *states.Auction, committed, ownCommitted []byte, own *states.Bid) (Outcome, error) {
	if own.AuctionID != auction.ID {
		return "", errors.Errorf("bid [%s] is not for auction [%s]", own.ID, auction.ID)
	}
	if auction.Status != states.Ended {
		return NotEnded, nil
	}
	ownExpected, err := Commitment(own)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(ownCommitted, ownExpected) {
		return HouseMisbehaved, nil
	}
	digest := sha256.Sum256(auction.WinningBid)
	if !bytes.Equal(digest[:], committed) {
		return HouseMisbehaved, nil
	}
	revealed := &states.Bid{}
	if err := json.Unmarshal(auction.WinningBid, revealed); err != nil {
		// The house published, and committed the hash of, something that is not
		// a bid.
		return HouseMisbehaved, nil //nolint:nilerr // a malformed reveal is the outcome, not a failure of the audit
	}
	if revealed.AuctionID != auction.ID || !auction.Winner.Equal(revealed.Bidder) {
		return HouseMisbehaved, nil
	}
	switch {
	case revealed.ID == own.ID:
		return Won, nil
	case Winner([]*states.Bid{revealed, own}) == own:
		return HouseMisbehaved, nil
	default:
		return Lost, nil
	}
}
