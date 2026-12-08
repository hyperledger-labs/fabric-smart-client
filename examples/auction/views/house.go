/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/examples/auction/states"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/state"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/kvs"
)

// The views the auction house runs.

// InitView registers the auction namespace with the house's committer, so the
// house follows the transactions committed there. Run it once, before the first
// auction.
type InitView struct{}

func (*InitView) Call(viewCtx view.Context) (any, error) {
	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting the default channel")
	}
	if err := ch.Committer().ProcessNamespace(Namespace); err != nil {
		return nil, errors.Wrapf(err, "failed processing namespace [%s]", Namespace)
	}
	return nil, nil
}

// InitViewFactory creates an InitView; it takes no input.
type InitViewFactory struct{}

func (*InitViewFactory) NewView([]byte) (view.View, error) { return &InitView{}, nil }

// CreateAuction is the input of CreateAuctionView.
type CreateAuction struct {
	// Item is what is being auctioned.
	Item string
}

// CreateAuctionView opens an auction and returns its ID. The house is the only
// party: it builds the transaction, endorses it itself, and submits it.
type CreateAuctionView struct {
	CreateAuction
}

func (c *CreateAuctionView) Call(viewCtx view.Context) (any, error) {
	house, err := myIdentity(viewCtx)
	if err != nil {
		return nil, err
	}

	tx, err := newTransaction(viewCtx, "create", house)
	if err != nil {
		return nil, err
	}

	// AddOutput assigns the auction its ID.
	auction := &states.Auction{Item: c.Item, Status: states.Open}
	if err := tx.AddOutput(viewCtx.Context(), auction); err != nil {
		return nil, errors.Wrap(err, "failed adding the auction")
	}

	if err := submit(viewCtx, tx, house); err != nil {
		return nil, errors.WithMessage(err, "failed creating the auction")
	}
	return auction.ID, nil
}

// CreateAuctionViewFactory creates a CreateAuctionView from a JSON
// CreateAuction.
type CreateAuctionViewFactory struct{}

func (*CreateAuctionViewFactory) NewView(in []byte) (view.View, error) {
	f := &CreateAuctionView{}
	if err := json.Unmarshal(in, &f.CreateAuction); err != nil {
		return nil, errors.Wrap(err, "failed decoding the input")
	}
	return f, nil
}

// RecordedBid is a bid the house endorsed, with the transaction that commits it.
type RecordedBid struct {
	TxID string
	Bid  states.Bid
}

// recordedBidKey is where the house keeps a bid it endorsed, grouped by auction.
// The key includes the bid's commitment: the bidder chooses the bid's ID, so it
// can send different bids under one ID, and each gets a record of its own.
// Reveal keeps the one whose commitment the ledger holds.
func recordedBidKey(bid *states.Bid) (string, error) {
	commitment, err := Commitment(bid)
	if err != nil {
		return "", err
	}
	return kvs.CreateCompositeKey("auction-bid", []string{bid.AuctionID, bid.ID, hex.EncodeToString(commitment)})
}

// BidResponderView is the house's side of PlaceBidView. It plays the role a
// chaincode plays in Fabric: it validates the transaction and endorses it, but
// it is ordinary Go code running on the house's own node. An error returned
// here reaches the bidder, and the house does not endorse.
type BidResponderView struct{}

func (*BidResponderView) Call(viewCtx view.Context) (any, error) {
	tx, err := state.ReceiveTransaction(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed receiving the bid")
	}

	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting the default channel")
	}
	qe, err := ch.Vault().NewQueryExecutor(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "failed opening a vault query")
	}
	bid, err := validateBid(viewCtx.Context(), qe, tx)
	_ = qe.Done()
	if err != nil {
		return nil, errors.WithMessagef(err, "rejected bid in transaction [%s]", tx.ID())
	}

	// Remember the bid before endorsing it. The house does not wait for the
	// transaction to commit: the bidder submits it, and Reveal keeps only the
	// bids whose transaction is committed as valid.
	store, err := kvsOf(viewCtx)
	if err != nil {
		return nil, err
	}
	key, err := recordedBidKey(bid)
	if err != nil {
		return nil, errors.Wrap(err, "failed building the bid key")
	}
	if err := store.Put(viewCtx.Context(), key, &RecordedBid{TxID: tx.ID(), Bid: *bid}); err != nil {
		return nil, errors.Wrapf(err, "failed recording bid [%s]", bid.ID)
	}

	if _, err := viewCtx.RunView(state.NewEndorseView(tx)); err != nil {
		return nil, errors.WithMessagef(err, "failed endorsing bid [%s]", bid.ID)
	}
	return nil, nil
}

// validateBid checks a bid transaction the way a chaincode would, and returns
// the bid in clear. It trusts nothing the bidder sent that it cannot check: it
// reads the auction from its own vault through qe, checks that the bid read
// the auction at that same version, and checks the bid against the hash written
// on the ledger.
func validateBid(ctx context.Context, qe driver.QueryExecutor, tx *state.Transaction) (*states.Bid, error) {
	namespaces, err := tx.Namespaces(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the namespaces")
	}
	if len(namespaces) != 1 || namespaces[0] != Namespace {
		return nil, errors.Errorf("expected only namespace [%s], got %v", Namespace, namespaces)
	}

	commands, err := tx.Commands()
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the commands")
	}
	if commands.Count() != 1 {
		return nil, errors.Errorf("expected a single command, got %d", commands.Count())
	}
	command := commands.At(0)
	if command.Name != "bid" || len(command.Ids) != 1 {
		return nil, errors.Errorf("expected command [bid] with the bidder as the only party")
	}

	// The transaction writes one key, the bid's, and reads two: the auction and
	// the bid's key while it is still absent.
	rws, err := tx.Namespace.RWSet(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the read-write set")
	}
	if rws.NumWrites(Namespace) != 1 || rws.NumReads(Namespace) != 2 {
		return nil, errors.Errorf("expected the bid as the only write and two reads, got %d writes and %d reads", rws.NumWrites(Namespace), rws.NumReads(Namespace))
	}

	// The bid in clear comes from transient data; the ledger gets its hash.
	bid := &states.Bid{}
	if err := tx.GetOutputAt(ctx, 0, bid); err != nil {
		return nil, errors.Wrap(err, "failed reading the bid")
	}
	key, written, err := rws.GetWriteAt(Namespace, 0)
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the bid's write")
	}
	// The bid's key is made from the auction's ID and the transaction's ID, so
	// it is never an auction's key. The bidder chooses the transaction's ID, so
	// the key alone does not stop a bid from landing on another bid of the same
	// auction: the read of the absent key below does.
	if err := CheckBidKey(key, tx.ID(), bid); err != nil {
		return nil, err
	}
	// GetOutputAt checked the bid against the hash too. Check it here as well,
	// or a bidder could commit one price and show the house another.
	if err := CheckCommitment(written, bid); err != nil {
		return nil, err
	}

	// One read is of the bid's key with no version: the committer rejects the
	// bid if the key exists by then. The other is of the auction the bid is for.
	var readsBidKey, readsAuction bool
	for i := range 2 {
		k, err := rws.GetReadKeyAt(Namespace, i)
		if err != nil {
			return nil, errors.Wrapf(err, "failed reading read [%d]", i)
		}
		switch k {
		case key:
			version, err := rws.GetReadVersion(Namespace, k)
			if err != nil {
				return nil, errors.Wrap(err, "failed reading the version of the bid's key")
			}
			readsBidKey = len(version) == 0
		case bid.AuctionID:
			readsAuction = true
		}
	}
	if !readsBidKey || !readsAuction {
		return nil, errors.Errorf("bid [%s] must read its auction and its own key while it is absent", bid.ID)
	}

	// The auction must still be open. tx.GetInputAt would take the auction's
	// value from transient data that the bidder controls, so the house reads the
	// auction from its own vault.
	read, err := qe.GetState(ctx, Namespace, bid.AuctionID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed reading auction [%s]", bid.AuctionID)
	}
	if read == nil || len(read.Raw) == 0 {
		return nil, errors.Errorf("auction [%s] not found", bid.AuctionID)
	}
	// The bid must read the auction at the version the house sees open. The
	// bidder records the version of its read, and the committer only checks that
	// it matches the ledger when the bid commits: a bid that read the version
	// the close will produce would commit after the close.
	version, err := rws.GetReadVersion(Namespace, bid.AuctionID)
	if err != nil {
		return nil, errors.Wrap(err, "failed reading the version of the auction's read")
	}
	if !bytes.Equal(version, read.Version) {
		return nil, errors.Errorf("bid [%s] must read auction [%s] at the version the house sees", bid.ID, bid.AuctionID)
	}
	auction := &states.Auction{}
	if err := json.Unmarshal(read.Raw, auction); err != nil {
		return nil, errors.Wrapf(err, "failed decoding auction [%s]", bid.AuctionID)
	}
	if auction.Status != states.Open {
		return nil, errors.Errorf("auction [%s] is not open", bid.AuctionID)
	}
	if !bid.Bidder.Equal(command.Ids[0]) {
		return nil, errors.Errorf("bid [%s] does not belong to the command's party", bid.ID)
	}
	if err := tx.HasBeenEndorsedBy(bid.Bidder); err != nil {
		return nil, errors.WithMessagef(err, "bid [%s] is not signed by its bidder", bid.ID)
	}
	if bid.Price == 0 {
		return nil, errors.Errorf("bid [%s] has no price", bid.ID)
	}
	return bid, nil
}

// CloseAuction is the input of CloseAuctionView.
type CloseAuction struct {
	AuctionID string
}

// CloseAuctionView stops the auction from accepting bids. Bids still in flight
// read the open auction's old version, so they fail at commit.
type CloseAuctionView struct {
	CloseAuction
}

func (c *CloseAuctionView) Call(viewCtx view.Context) (any, error) {
	house, err := myIdentity(viewCtx)
	if err != nil {
		return nil, err
	}

	tx, err := newTransaction(viewCtx, "close", house)
	if err != nil {
		return nil, err
	}

	auction := &states.Auction{}
	if err := tx.AddInputByLinearID(viewCtx.Context(), c.AuctionID, auction); err != nil {
		return nil, errors.Wrapf(err, "failed reading auction [%s]", c.AuctionID)
	}
	if auction.Status != states.Open {
		return nil, errors.Errorf("auction [%s] is not open", auction.ID)
	}
	auction.Status = states.Closed
	if err := tx.AddOutput(viewCtx.Context(), auction); err != nil {
		return nil, errors.Wrap(err, "failed adding the auction")
	}

	if err := submit(viewCtx, tx, house); err != nil {
		return nil, errors.WithMessagef(err, "failed closing auction [%s]", auction.ID)
	}
	return nil, nil
}

// CloseAuctionViewFactory creates a CloseAuctionView from a JSON CloseAuction.
type CloseAuctionViewFactory struct{}

func (*CloseAuctionViewFactory) NewView(in []byte) (view.View, error) {
	f := &CloseAuctionView{}
	if err := json.Unmarshal(in, &f.CloseAuction); err != nil {
		return nil, errors.Wrap(err, "failed decoding the input")
	}
	return f, nil
}

// Reveal is the input of RevealView.
type Reveal struct {
	AuctionID string
}

// RevealView ends a closed auction and returns the winning bid. Among the bids
// the house endorsed whose transaction is valid, it picks the winner and
// publishes it in clear. Anyone can hash the published bid and compare it with
// the commitment on the ledger.
type RevealView struct {
	Reveal
}

func (r *RevealView) Call(viewCtx view.Context) (any, error) {
	house, err := myIdentity(viewCtx)
	if err != nil {
		return nil, err
	}

	tx, err := newTransaction(viewCtx, "reveal", house)
	if err != nil {
		return nil, err
	}

	auction := &states.Auction{}
	if err := tx.AddInputByLinearID(viewCtx.Context(), r.AuctionID, auction); err != nil {
		return nil, errors.Wrapf(err, "failed reading auction [%s]", r.AuctionID)
	}
	// Once the close is committed, every bid transaction is final: a later one
	// fails at commit because it read the open auction. This relies on the
	// house's vault reporting the status of transactions it did not submit,
	// which on Chaguar it asks the committer for.
	if auction.Status != states.Closed {
		return nil, errors.Errorf("auction [%s] is not closed", auction.ID)
	}

	bids, err := validBids(viewCtx, auction.ID)
	if err != nil {
		return nil, err
	}
	winner := Winner(bids)
	if winner == nil {
		return nil, errors.Errorf("auction [%s] has no valid bids", auction.ID)
	}

	// Publish the winning bid's preimage: the exact bytes its commitment hashed.
	raw, err := json.Marshal(winner)
	if err != nil {
		return nil, errors.Wrap(err, "failed encoding the winning bid")
	}
	auction.Status = states.Ended
	auction.Winner = winner.Bidder
	auction.WinningBid = raw
	if err := tx.AddOutput(viewCtx.Context(), auction); err != nil {
		return nil, errors.Wrap(err, "failed adding the auction")
	}

	if err := submit(viewCtx, tx, house); err != nil {
		return nil, errors.WithMessagef(err, "failed revealing the winner of auction [%s]", auction.ID)
	}
	return winner, nil
}

// validBids returns the bids the house endorsed for the auction whose
// transaction committed as valid. A bid the house endorsed may still have
// failed to commit, for example by racing the close.
func validBids(viewCtx view.Context, auctionID string) ([]*states.Bid, error) {
	store, err := kvsOf(viewCtx)
	if err != nil {
		return nil, err
	}
	it, err := store.GetByPartialCompositeID(viewCtx.Context(), "auction-bid", []string{auctionID})
	if err != nil {
		return nil, errors.Wrapf(err, "failed listing the bids of auction [%s]", auctionID)
	}
	defer func() { _ = it.Close() }()

	_, ch, err := fabric.GetDefaultChannel(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting the default channel")
	}
	qe, err := ch.Vault().NewQueryExecutor(viewCtx.Context())
	if err != nil {
		return nil, errors.Wrap(err, "failed opening a vault query")
	}
	defer func() { _ = qe.Done() }()
	var bids []*states.Bid
	for it.HasNext() {
		rec := &RecordedBid{}
		if _, err := it.Next(rec); err != nil {
			return nil, errors.Wrap(err, "failed reading a recorded bid")
		}
		code, _, err := ch.Vault().Status(viewCtx.Context(), rec.TxID)
		if err != nil {
			return nil, errors.Wrapf(err, "failed reading the status of transaction [%s]", rec.TxID)
		}
		if code != driver.Valid {
			continue
		}
		// Count the bid only if the ledger holds its commitment: the record is the
		// house's own copy, and the ledger is what every bidder audits against.
		key, err := rec.Bid.GetLinearID()
		if err != nil {
			return nil, errors.Wrapf(err, "failed building the key of bid [%s]", rec.Bid.ID)
		}
		committed, err := committedValue(viewCtx, qe, key)
		if err != nil {
			return nil, err
		}
		if CheckCommitment(committed, &rec.Bid) == nil {
			bids = append(bids, &rec.Bid)
		}
	}
	return bids, nil
}

// RevealViewFactory creates a RevealView from a JSON Reveal.
type RevealViewFactory struct{}

func (*RevealViewFactory) NewView(in []byte) (view.View, error) {
	f := &RevealView{}
	if err := json.Unmarshal(in, &f.Reveal); err != nil {
		return nil, errors.Wrap(err, "failed decoding the input")
	}
	return f, nil
}
