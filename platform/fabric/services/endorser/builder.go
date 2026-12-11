/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"context"
	"slices"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/txopts"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

// errNoViewContext is returned by the functions that take a view context when it is nil.
var errNoViewContext = errors.New("view context must be set")

// newWithOptions creates a transaction from opts, or decodes it from raw, an envelope
// if envelope is set, when raw is set. fabric.WithNetwork picks the network, and the
// creator defaults to the network's default identity.
func newWithOptions(ctx context.Context, sp view.ServiceProvider, raw []byte, envelope bool, opts ...fabric.TransactionOption) (*Transaction, error) {
	o, err := txopts.Compile(opts)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to compile options")
	}
	logger.Debugf("NewTransaction [%s,%s,%s]", o.Creator.UniqueID(), o.Channel, logging.SHA256Base64(raw))
	defer logger.Debugf("NewTransaction...done.")

	if sp == nil {
		return nil, errors.New("service provider must be set")
	}
	fNetwork, err := fabric.GetFabricNetworkService(sp, o.Network)
	if err != nil {
		return nil, errors.WithMessagef(err, "fabric network service [%s] not found", o.Network)
	}
	if len(o.Creator) == 0 {
		opts = append(slices.Clone(opts), fabric.WithCreator(fNetwork.IdentityProvider().DefaultIdentity()))
	}

	var fabricTransaction *fabric.Transaction
	switch {
	case len(raw) == 0:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransaction(ctx, opts...)
	case envelope:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransactionFromEnvelopeBytes(ctx, raw, opts...)
	default:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransactionFromBytes(ctx, raw, opts...)
	}

	if err != nil {
		return nil, err
	}
	return &Transaction{
		ServiceProvider: sp,
		Transaction:     fabricTransaction,
	}, nil
}

// receivedTransactionFromBytes decodes bytes received from sender on the local
// network whose channel matches the ChannelKey in bytes; see routeReceived.
// Bytes without a key are decoded on the default network, and sender names the
// sender in the warning logged for them. It does not validate the transaction.
func receivedTransactionFromBytes(ctx context.Context, sp view.ServiceProvider, sender string, bytes []byte) (*Transaction, error) {
	network, key, err := routeReceived(ctx, sp, sender, bytes)
	if err != nil {
		return nil, err
	}
	tx, err := newWithOptions(ctx, sp, bytes, false, fabric.WithNetwork(network))
	if err != nil {
		return nil, err
	}
	// The key picks the network; the transaction must also be on the key's channel.
	if key != nil && tx.Channel() != key.Channel {
		tx.Close()
		return nil, errors.Errorf("transaction channel [%s] does not match its channel key [%s]", tx.Channel(), key.Channel)
	}
	return tx, nil
}

// NewTransaction creates a transaction from opts under the context of viewCtx and
// closes it if the view fails. fabric.WithNetwork, fabric.WithChannel and
// fabric.WithCreator pick the network, the channel and the creator; each defaults to
// the default one. fabric.WithTxID sets its ID. Receiving endorsers refuse a txID other
// than the one TransactionManager().ComputeTxID derives from the nonce, creator and
// channel (ValidateReceived), so tests use the option to forge one.
func NewTransaction(viewCtx view.Context, opts ...fabric.TransactionOption) (*Transaction, error) {
	if viewCtx == nil {
		return nil, errNoViewContext
	}
	tx, err := newWithOptions(viewCtx.Context(), viewCtx, nil, false, opts...)
	if err != nil {
		return nil, err
	}
	viewCtx.OnError(tx.Close)
	return tx, nil
}

// NewTransactionWith is NewTransaction for code that runs outside a view, such as the
// state vault service: it uses ctx and sp instead of a view context, and the caller
// closes the transaction.
func NewTransactionWith(ctx context.Context, sp view.ServiceProvider, opts ...fabric.TransactionOption) (*Transaction, error) {
	return newWithOptions(ctx, sp, nil, false, opts...)
}

// NewTransactionFromBytes decodes a transaction received from the caller of the
// session of viewCtx; see NewTransactionFromPeer.
func NewTransactionFromBytes(viewCtx view.Context, bytes []byte) (*Transaction, error) {
	if viewCtx == nil {
		return nil, errNoViewContext
	}
	return NewTransactionFromPeer(viewCtx, sessionCaller(viewCtx), bytes)
}

// NewTransactionFromPeer decodes a transaction received from peer on the local
// network whose channel matches the ChannelKey in bytes, the default network if
// bytes carry no key, and validates it with ValidateReceived against that
// network before returning it. It closes the transaction if the view fails. A
// failure that wraps ErrRejectedTransaction is counted as a rejection of peer.
func NewTransactionFromPeer(viewCtx view.Context, peer view.Identity, bytes []byte) (*Transaction, error) {
	if viewCtx == nil {
		return nil, errNoViewContext
	}
	tx, err := receivedTransactionFromBytes(viewCtx.Context(), viewCtx, peer.String(), bytes)
	if err != nil {
		return nil, err
	}
	if err := checkReceived(viewCtx, peer, tx.Transaction); err != nil {
		tx.Close()
		return nil, err
	}
	viewCtx.OnError(tx.Close)
	return tx, nil
}

// NewTransactionFromEnvelopeBytes decodes an endorser transaction envelope. An envelope
// carries no channel key, so fabric.WithNetwork names the local network it belongs to,
// the default network if it is not set.
func NewTransactionFromEnvelopeBytes(ctx context.Context, sp view.ServiceProvider, bytes []byte, opts ...fabric.TransactionOption) (*Transaction, error) {
	return newWithOptions(ctx, sp, bytes, true, opts...)
}
