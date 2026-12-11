/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"crypto/rand"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/auction/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// The view of a cheating bidder, which the suite runs to show that the house's
// checks hold against a client that does not follow the protocol.

// ForgedBid is the input of ForgedBidView.
type ForgedBid struct {
	AuctionID string
	Price     uint64
	// House is the FSC node of the auction house.
	House view.Identity
}

// ForgedBidView bids on an auction that may already be closed. It reads the
// auction at its current version, as an honest bid does, and adds to the
// transaction's transient data a copy of the auction that says it is open. A
// house that took the auction from the transaction instead of from the ledger
// would see an open auction and endorse the bid.
type ForgedBidView struct {
	ForgedBid
}

func (f *ForgedBidView) Call(viewCtx view.Context) (any, error) {
	me, err := myIdentity(viewCtx)
	if err != nil {
		return nil, err
	}
	tx, err := newTransaction(viewCtx, "bid", me)
	if err != nil {
		return nil, err
	}
	auction := &states.Auction{}
	if err := tx.AddInputByLinearID(viewCtx.Context(), f.AuctionID, auction); err != nil {
		return nil, errors.Wrapf(err, "failed reading auction [%s]", f.AuctionID)
	}

	// The forgery: a copy of the auction in transient data, where the state
	// service looks for the preimage of a hash-hidden state.
	open := *auction
	open.Status = states.Open
	raw, err := json.Marshal(&open)
	if err != nil {
		return nil, errors.Wrap(err, "failed encoding the forged auction")
	}
	mapping, err := json.Marshal(map[string][]byte{"_root_": raw})
	if err != nil {
		return nil, errors.Wrap(err, "failed encoding the forged mapping")
	}
	key, err := kvs.CreateCompositeKey("field_mapping", []string{Namespace, auction.ID})
	if err != nil {
		return nil, errors.Wrap(err, "failed building the mapping key")
	}
	if err := tx.SetTransient(key, mapping); err != nil {
		return nil, errors.Wrap(err, "failed adding the forged auction")
	}

	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.Wrap(err, "failed generating the nonce")
	}
	// Apart from the forgery, the bid is built as PlaceBidView builds it.
	bid := &states.Bid{ID: tx.ID(), AuctionID: auction.ID, Bidder: me, Price: f.Price, Nonce: nonce}
	bidKey, err := bid.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "failed building the bid's key")
	}
	if err := readAbsent(viewCtx.Context(), tx, bidKey); err != nil {
		return nil, err
	}
	if err := tx.AddOutput(viewCtx.Context(), bid, state.WithHashHiding()); err != nil {
		return nil, errors.Wrap(err, "failed adding the bid")
	}
	if err := submit(viewCtx, tx, me, f.House); err != nil {
		return nil, errors.WithMessage(err, "failed placing the forged bid")
	}
	return bid.ID, nil
}

// ForgedBidViewFactory creates a ForgedBidView from a JSON ForgedBid.
type ForgedBidViewFactory struct{}

func (*ForgedBidViewFactory) NewView(in []byte) (view.View, error) {
	f := &ForgedBidView{}
	if err := json.Unmarshal(in, &f.ForgedBid); err != nil {
		return nil, errors.Wrap(err, "failed decoding the input")
	}
	return f, nil
}

// EarlyBid is the input of EarlyBidView.
type EarlyBid struct {
	AuctionID string
	Price     uint64
	// House is the FSC node of the auction house.
	House view.Identity
}

// EarlyBidView asks the house to endorse a bid whose read of the auction
// records the version the auction will have after its next change, the close.
// A house that endorsed it would let the bidder hold the transaction and submit
// it once the close commits: the read would then match the ledger, and the bid
// would commit after the close. The view returns once the house has endorsed
// or refused; it never submits.
type EarlyBidView struct {
	EarlyBid
}

func (e *EarlyBidView) Call(viewCtx view.Context) (any, error) {
	me, err := myIdentity(viewCtx)
	if err != nil {
		return nil, err
	}
	tx, err := newTransaction(viewCtx, "bid", me)
	if err != nil {
		return nil, err
	}

	// The cheat: read the auction at the version after the current one.
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting the default channel")
	}
	qe, err := ch.Vault().NewQueryExecutor(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "failed opening a vault query")
	}
	read, err := qe.GetState(viewCtx.Context(), Namespace, e.AuctionID)
	_ = qe.Done()
	if err != nil || read == nil {
		return nil, errors.Errorf("failed reading auction [%s]", e.AuctionID)
	}
	next := chaguar.MarshalVersion(chaguar.UnmarshalVersion(read.Version) + 1)
	rws, err := tx.Namespace.RWSet(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the read-write set")
	}
	if err := rws.AddReadAt(viewCtx.Context(), Namespace, e.AuctionID, next); err != nil {
		return nil, errors.Wrap(err, "failed adding the early read")
	}

	// Apart from the read, the bid is built as PlaceBidView builds it.
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.Wrap(err, "failed generating the nonce")
	}
	bid := &states.Bid{ID: tx.ID(), AuctionID: e.AuctionID, Bidder: me, Price: e.Price, Nonce: nonce}
	bidKey, err := bid.GetLinearID()
	if err != nil {
		return nil, errors.Wrap(err, "failed building the bid's key")
	}
	if err := readAbsent(viewCtx.Context(), tx, bidKey); err != nil {
		return nil, err
	}
	if err := tx.AddOutput(viewCtx.Context(), bid, state.WithHashHiding()); err != nil {
		return nil, errors.Wrap(err, "failed adding the bid")
	}
	if _, err := viewCtx.RunView(state.NewCollectEndorsementsView(tx, me, e.House)); err != nil {
		return nil, errors.WithMessage(err, "failed collecting endorsements")
	}
	return bid.ID, nil
}

// EarlyBidViewFactory creates an EarlyBidView from a JSON EarlyBid.
type EarlyBidViewFactory struct{}

func (*EarlyBidViewFactory) NewView(in []byte) (view.View, error) {
	f := &EarlyBidView{}
	if err := json.Unmarshal(in, &f.EarlyBid); err != nil {
		return nil, errors.Wrap(err, "failed decoding the input")
	}
	return f, nil
}
