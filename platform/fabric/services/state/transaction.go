/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import (
	"reflect"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	commsession "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
)

type Transaction struct {
	*endorser.Transaction
	*Namespace
}

func Wrap(tx *endorser.Transaction) (*Transaction, error) {
	if err := SetCertificationType(tx, ChaincodeCertification, nil); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   namespaceForTransaction(tx),
	}, nil
}

// NewTransaction returns a new instance of a state-based transaction that embeds a single namespace.
func NewTransaction(viewCtx view.Context) (*Transaction, error) {
	tx, err := endorser.NewTransaction(viewCtx)
	if err != nil {
		return nil, err
	}

	if err := SetCertificationType(tx, ChaincodeCertification, nil); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   namespaceForTransaction(tx),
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
	tx, err := endorser.NewTransactionWithSigner(
		viewCtx,
		fns.Name(),
		fns.ConfigService().DefaultChannel(),
		anonIdentity,
	)
	if err != nil {
		return nil, err
	}

	if err := SetCertificationType(tx, ChaincodeCertification, nil); err != nil {
		return nil, errors.Wrap(err, "failed appending certification")
	}

	return &Transaction{
		Transaction: tx,
		Namespace:   namespaceForTransaction(tx),
	}, nil
}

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
		Namespace:   namespaceForTransaction(tx),
	}, nil
}

// certifierFromProvider returns the Certifier registered on sp, or ChaincodeCertifier.
func certifierFromProvider(sp driver.Provider) Certifier {
	if sp != nil {
		if s, err := sp.GetService(reflect.TypeFor[Certifier]()); err == nil {
			if c, ok := s.(Certifier); ok {
				return c
			}
		}
	}
	return &ChaincodeCertifier{}
}

// providerOf returns tx.Provider, or nil when tx is nil.
func providerOf(tx *endorser.Transaction) driver.Provider {
	if tx == nil {
		return nil
	}
	return tx.Provider
}

// namespaceForTransaction builds a Namespace with the platform certifier from tx.Provider.
func namespaceForTransaction(tx *endorser.Transaction) *Namespace {
	return newNamespace(tx, "", false, certifierFromProvider(providerOf(tx)))
}

type receiveTransactionView struct {
	party view.Identity
}

func NewReceiveTransactionView() *receiveTransactionView {
	return &receiveTransactionView{}
}

func NewReceiveTransactionFromView(party view.Identity) *receiveTransactionView {
	return &receiveTransactionView{party: party}
}

// ReceiveTransaction runs the receiveTransactionView that expects on the context's session
// a byte representation of a state transaction.
func ReceiveTransaction(viewCtx view.Context) (*Transaction, error) {
	txBoxed, err := viewCtx.RunView(NewReceiveTransactionView(), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	cctx, ok := txBoxed.(*Transaction)
	if !ok {
		return nil, errors.Errorf("unexpected view result type [%T]", txBoxed)
	}
	return cctx, nil
}

func ReceiveTransactionFrom(viewCtx view.Context, party view.Identity) (*Transaction, error) {
	txBoxed, err := viewCtx.RunView(NewReceiveTransactionFromView(party), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	cctx, ok := txBoxed.(*Transaction)
	if !ok {
		return nil, errors.Errorf("unexpected view result type [%T]", txBoxed)
	}
	return cctx, nil
}

func (f *receiveTransactionView) Call(viewCtx view.Context) (any, error) {
	// Wait to receive a transaction back
	var session view.Session
	if f.party.IsNone() {
		session = viewCtx.Session()
	} else {
		var err error
		session, err = viewCtx.GetSession(viewCtx.Initiator(), f.party, f)
		if err != nil {
			return nil, err
		}
	}

	payload, err := commsession.ReadMessage(viewCtx.Context(), session, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if f.party.IsNone() {
		return NewTransactionFromBytes(viewCtx, payload)
	}
	return newTransactionFromPeer(viewCtx, f.party, payload)
}

type sendTransactionView struct {
	tx      *Transaction
	parties []view.Identity
}

func NewSendTransactionView(tx *Transaction, parties ...view.Identity) *sendTransactionView {
	return &sendTransactionView{tx: tx, parties: parties}
}

func (f *sendTransactionView) Call(viewCtx view.Context) (any, error) {
	for _, party := range f.parties {
		logger.Debugf("Send transaction to [%s]", logging.SHA256Base64(party))

		if viewCtx.IsMe(party) {
			logger.Debugf("This is me %s, do not send.", logging.Base64(party))
			continue
		}

		if err := endorser.RequireChannelKey(viewCtx.Context(), f.tx.Transaction.Transaction); err != nil {
			return nil, err
		}
		txRaw, err := f.tx.Bytes()
		if err != nil {
			return nil, errors.Wrap(err, "failed marshalling transaction content")
		}

		session, err := viewCtx.GetSession(viewCtx.Initiator(), party)
		if err != nil {
			return nil, errors.Wrap(err, "failed getting session")
		}
		txRaw, err = endorser.WireBytes(f.tx.Transaction, txRaw)
		if err != nil {
			return nil, errors.WithMessage(err, "failed encoding transaction")
		}

		// Send transaction
		err = session.Send(viewCtx.Context(), txRaw)
		if err != nil {
			return nil, errors.Wrap(err, "failed sending transaction content")
		}
	}
	return nil, nil
}

type sendTransactionBackView struct {
	tx *Transaction
}

func NewSendTransactionBackView(tx *Transaction) *sendTransactionBackView {
	return &sendTransactionBackView{tx: tx}
}

func (f *sendTransactionBackView) Call(viewCtx view.Context) (any, error) {
	if err := endorser.RequireChannelKey(viewCtx.Context(), f.tx.Transaction.Transaction); err != nil {
		return nil, err
	}
	txRaw, err := f.tx.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "failed marshalling transaction content")
	}

	session := viewCtx.Session()
	txRaw, err = endorser.WireBytes(f.tx.Transaction, txRaw)
	if err != nil {
		return nil, errors.WithMessage(err, "failed encoding transaction")
	}

	// Send transaction
	err = session.Send(viewCtx.Context(), txRaw)
	if err != nil {
		return nil, errors.Wrap(err, "failed sending transaction content")
	}

	return nil, nil
}

func SendAndReceiveTransaction(viewCtx view.Context, tx *Transaction, party view.Identity) (*Transaction, error) {
	_, err := viewCtx.RunView(NewSendTransactionView(tx, party), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	return ReceiveTransactionFrom(viewCtx, party)
}

func SendBackAndReceiveTransaction(viewCtx view.Context, tx *Transaction) (*Transaction, error) {
	_, err := viewCtx.RunView(NewSendTransactionBackView(tx), view.WithSameContext())
	if err != nil {
		return nil, err
	}

	return ReceiveTransaction(viewCtx)
}
