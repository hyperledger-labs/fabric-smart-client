/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
)

// Transaction is a state-based transaction: an [endorser.Transaction] with a
// single [Namespace] that holds its states. Create it with [NewTransaction] or
// [NewTransactionFromBytes].
type Transaction struct {
	*endorser.Transaction
	*Namespace
}

// Wrap returns tx as a state-based [Transaction] and marks it, in its transient
// data, as certified by chaincode.
func Wrap(tx *endorser.Transaction) (*Transaction, error) {
	if err := setCertificationType(tx); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   newNamespace(tx),
	}, nil
}

// NewTransaction returns a new instance of a state-based transaction that embeds a single namespace.
func NewTransaction(viewCtx view.Context) (*Transaction, error) {
	tx, err := endorser.NewTransaction(viewCtx)
	if err != nil {
		return nil, err
	}

	if err := setCertificationType(tx); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   newNamespace(tx),
	}, nil
}

// NewAnonymousTransaction returns a new instance of a state-based transaction that embeds a single namespace and is signed
// by an anonymous identity
func NewAnonymousTransaction(viewCtx view.Context) (*Transaction, error) {
	fns, err := fabric.GetDefaultFNS(viewCtx)
	if err != nil {
		return nil, err
	}
	anonIdentity, err := fns.LocalMembership().AnonymousIdentity(viewCtx.Context())
	if err != nil {
		return nil, errors.WithMessage(err, "failed getting anonymous identity")
	}
	tx, err := endorser.NewTransaction(
		viewCtx,
		fabric.WithNetwork(fns.Name()),
		fabric.WithChannel(fns.ConfigService().DefaultChannel()),
		fabric.WithCreator(anonIdentity),
	)
	if err != nil {
		return nil, err
	}

	if err := setCertificationType(tx); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   newNamespace(tx),
	}, nil
}

// NewTransactionFromBytes decodes a state transaction received from the caller of the
// session of viewCtx, as [endorser.NewTransactionFromBytes] does.
func NewTransactionFromBytes(viewCtx view.Context, raw []byte) (*Transaction, error) {
	tx, err := endorser.NewTransactionFromBytes(viewCtx, raw)
	return wrapReceived(tx, err)
}

// newTransactionFromPeer decodes and validates a transaction received from peer.
func newTransactionFromPeer(viewCtx view.Context, peer view.Identity, raw []byte) (*Transaction, error) {
	tx, err := endorser.NewTransactionFromPeer(viewCtx, peer, raw)
	return wrapReceived(tx, err)
}

func wrapReceived(tx *endorser.Transaction, err error) (*Transaction, error) {
	if err != nil {
		return nil, err
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   newNamespace(tx),
	}, nil
}

type receiveTransactionView struct {
	party view.Identity
}

func newReceiveTransactionView() *receiveTransactionView {
	return &receiveTransactionView{}
}

func newReceiveTransactionFromView(party view.Identity) *receiveTransactionView {
	return &receiveTransactionView{party: party}
}

// ReceiveTransaction reads a state transaction from the context's session, waiting up to 10
// seconds for it, and decodes it.
func ReceiveTransaction(viewCtx view.Context) (*Transaction, error) {
	txBoxed, err := viewCtx.RunView(newReceiveTransactionView(), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	cctx, ok := txBoxed.(*Transaction)
	if !ok {
		return nil, errors.Errorf("unexpected view result type [%T]", txBoxed)
	}
	return cctx, nil
}

// ReceiveTransactionFrom reads a state transaction from party, on the session the initiator
// has with party, waiting up to 10 seconds for it, and decodes and validates it as
// [endorser.NewTransactionFromPeer] does.
func ReceiveTransactionFrom(viewCtx view.Context, party view.Identity) (*Transaction, error) {
	txBoxed, err := viewCtx.RunView(newReceiveTransactionFromView(party), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	cctx, ok := txBoxed.(*Transaction)
	if !ok {
		return nil, errors.Errorf("unexpected view result type [%T]", txBoxed)
	}
	return cctx, nil
}

func (v *receiveTransactionView) Call(viewCtx view.Context) (any, error) {
	// Wait to receive a transaction back
	var sess view.Session
	if v.party.IsNone() {
		sess = viewCtx.Session()
	} else {
		var err error
		sess, err = viewCtx.GetSession(viewCtx.Initiator(), v.party, v)
		if err != nil {
			return nil, err
		}
	}

	payload, err := session.ReadMessage(viewCtx.Context(), sess, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if v.party.IsNone() {
		return NewTransactionFromBytes(viewCtx, payload)
	}
	return newTransactionFromPeer(viewCtx, v.party, payload)
}

type sendTransactionView struct {
	tx      *Transaction
	parties []view.Identity
}

func newSendTransactionView(tx *Transaction, parties ...view.Identity) *sendTransactionView {
	return &sendTransactionView{tx: tx, parties: parties}
}

func (v *sendTransactionView) Call(viewCtx view.Context) (any, error) {
	for _, party := range v.parties {
		logger.Debugf("Send transaction to [%s]", logging.SHA256Base64(party))

		if viewCtx.IsMe(party) {
			logger.Debugf("This is me %s, do not send.", logging.Base64(party))
			continue
		}

		if err := endorser.RequireChannelKey(viewCtx.Context(), v.tx.Transaction.Transaction); err != nil {
			return nil, err
		}
		txRaw, err := v.tx.Bytes()
		if err != nil {
			return nil, errors.Wrap(err, "failed marshalling transaction content")
		}

		sess, err := viewCtx.GetSession(viewCtx.Initiator(), party)
		if err != nil {
			return nil, errors.Wrap(err, "failed getting session")
		}
		txRaw, err = endorser.WireBytes(v.tx.Transaction, txRaw)
		if err != nil {
			return nil, errors.WithMessage(err, "failed encoding transaction")
		}

		// Send transaction
		err = sess.Send(viewCtx.Context(), txRaw)
		if err != nil {
			return nil, errors.Wrap(err, "failed sending transaction content")
		}
	}
	return nil, nil
}

type sendTransactionBackView struct {
	tx *Transaction
}

func newSendTransactionBackView(tx *Transaction) *sendTransactionBackView {
	return &sendTransactionBackView{tx: tx}
}

func (v *sendTransactionBackView) Call(viewCtx view.Context) (any, error) {
	if err := endorser.RequireChannelKey(viewCtx.Context(), v.tx.Transaction.Transaction); err != nil {
		return nil, err
	}
	txRaw, err := v.tx.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "failed marshalling transaction content")
	}

	sess := viewCtx.Session()
	txRaw, err = endorser.WireBytes(v.tx.Transaction, txRaw)
	if err != nil {
		return nil, errors.WithMessage(err, "failed encoding transaction")
	}

	// Send transaction
	err = sess.Send(viewCtx.Context(), txRaw)
	if err != nil {
		return nil, errors.Wrap(err, "failed sending transaction content")
	}

	return nil, nil
}

// SendAndReceiveTransaction sends tx to party and returns the transaction party sends back,
// as [ReceiveTransactionFrom] reads it.
func SendAndReceiveTransaction(viewCtx view.Context, tx *Transaction, party view.Identity) (*Transaction, error) {
	_, err := viewCtx.RunView(newSendTransactionView(tx, party), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	return ReceiveTransactionFrom(viewCtx, party)
}

// SendBackAndReceiveTransaction sends tx back on the context's session and returns the
// transaction that arrives next on it, as [ReceiveTransaction] reads it.
func SendBackAndReceiveTransaction(viewCtx view.Context, tx *Transaction) (*Transaction, error) {
	_, err := viewCtx.RunView(newSendTransactionBackView(tx), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	return ReceiveTransaction(viewCtx)
}
