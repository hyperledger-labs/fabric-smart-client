/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"context"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

var logger = logging.MustGetLogger()

// errNoViewContext is returned by the functions that take a view context when it is nil.
var errNoViewContext = errors.New("view context must be set")

// newWithOptions creates a transaction on the default network from opts.
func newWithOptions(ctx context.Context, sp services.Provider, opts ...fabric.TransactionOption) (*Transaction, error) {
	fabricOptions, err := fabric.CompileTransactionOptions(opts...)
	if err != nil {
		return nil, errors.WithMessage(err, "failed to compile options")
	}
	return buildFromOptions(ctx, sp, "", nil, false, fabricOptions)
}

// receivedTransactionFromBytes decodes bytes received from sender on the local
// network whose channel matches the ChannelKey in bytes; see routeReceived.
// Bytes without a key are decoded on the default network, and sender names the
// sender in the warning logged for them. It does not validate the transaction.
func receivedTransactionFromBytes(ctx context.Context, sp services.Provider, sender string, bytes []byte) (*Transaction, error) {
	network, key, err := routeReceived(ctx, sp, sender, bytes)
	if err != nil {
		return nil, err
	}
	tx, err := buildTransaction(ctx, sp, nil, network, "", bytes, false)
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

// buildTransaction creates an endorser transaction with creator on channel of
// network, or decodes it from raw, an envelope if envelope is set, when raw is set.
func buildTransaction(ctx context.Context, sp services.Provider, creator []byte, network, channel string, raw []byte, envelope bool) (*Transaction, error) {
	return buildFromOptions(ctx, sp, network, raw, envelope, &fabric.TransactionOptions{
		Creator:         creator,
		Channel:         channel,
		TransactionType: fabric.EndorserTransaction,
	})
}

// buildFromOptions creates a transaction on network from o, or decodes it from raw
// when raw is set. ctx takes precedence over o.Ctx.
func buildFromOptions(ctx context.Context, sp services.Provider, network string, raw []byte, envelope bool, o *fabric.TransactionOptions) (*Transaction, error) {
	creator := o.Creator
	logger.Debugf("NewTransaction [%s,%s,%s]", creator.UniqueID(), o.Channel, logging.SHA256Base64(raw))
	defer logger.Debugf("NewTransaction...done.")

	if sp == nil {
		return nil, errors.New("service provider must be set")
	}
	fNetwork, err := fabric.GetFabricNetworkService(sp, network)
	if err != nil {
		return nil, errors.WithMessagef(err, "fabric network service [%s] not found", network)
	}
	if len(creator) == 0 {
		creator = fNetwork.IdentityProvider().DefaultIdentity()
	}

	options := []fabric.TransactionOption{
		fabric.WithCreator(creator),
		fabric.WithNonce(o.Nonce),
		fabric.WithChannel(o.Channel),
		fabric.WithContext(ctx),
		fabric.WithTransactionType(o.TransactionType),
		fabric.WithRawRequest(o.RawRequest),
		fabric.WithTxID(o.TxID),
	}

	var fabricTransaction *fabric.Transaction
	switch {
	case len(raw) == 0:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransaction(options...)
	case envelope:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransactionFromEnvelopeBytes(raw, options...)
	default:
		fabricTransaction, err = fNetwork.TransactionManager().NewTransactionFromBytes(raw, options...)
	}

	if err != nil {
		return nil, err
	}
	return &Transaction{
		Provider:    sp,
		Transaction: fabricTransaction,
	}, nil
}

// NewTransaction creates a transaction on the default network from opts under
// the context of viewCtx and closes it if the view fails. fabric.WithTxID sets
// its ID. Receiving endorsers refuse a txID other than the one
// TransactionManager().ComputeTxID derives from the nonce, creator and channel
// (ValidateReceived), so tests use the option to forge one.
func NewTransaction(viewCtx view.Context, opts ...fabric.TransactionOption) (*Transaction, error) {
	if viewCtx == nil {
		return nil, errNoViewContext
	}
	tx, err := newWithOptions(viewCtx.Context(), viewCtx, opts...)
	if err != nil {
		return nil, err
	}
	viewCtx.OnError(tx.Close)
	return tx, nil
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
// failure that wraps ErrInvalidTransaction is reported to security.Rejections
// under peer.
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

// NewTransactionWithSigner creates a transaction on channel of network with
// creator id under the context of viewCtx, and closes it if the view fails. An
// empty network or channel, or a nil id, selects the default one.
func NewTransactionWithSigner(viewCtx view.Context, network, channel string, id view.Identity) (*Transaction, error) {
	if viewCtx == nil {
		return nil, errNoViewContext
	}
	tx, err := buildTransaction(viewCtx.Context(), viewCtx, id, network, channel, nil, false)
	if err != nil {
		return nil, err
	}
	viewCtx.OnError(tx.Close)
	return tx, nil
}

// NewTransactionWith is NewTransactionWithSigner outside a view: it uses ctx and
// sp, and the caller closes the transaction.
func NewTransactionWith(ctx context.Context, sp services.Provider, network, channel string, id view.Identity) (*Transaction, error) {
	return buildTransaction(ctx, sp, id, network, channel, nil, false)
}

// NewTransactionFromEnvelopeBytes decodes an endorser transaction envelope on the
// default network; see NewTransactionFromEnvelopeBytesOn.
func NewTransactionFromEnvelopeBytes(ctx context.Context, sp services.Provider, bytes []byte) (*Transaction, error) {
	return NewTransactionFromEnvelopeBytesOn(ctx, sp, "", bytes)
}

// NewTransactionFromEnvelopeBytesOn decodes an endorser transaction envelope on the
// local network named network, the default network if it is empty. An envelope
// carries no channel key, so the caller names the network it belongs to.
func NewTransactionFromEnvelopeBytesOn(ctx context.Context, sp services.Provider, network string, bytes []byte) (*Transaction, error) {
	return buildTransaction(ctx, sp, nil, network, "", bytes, true)
}
