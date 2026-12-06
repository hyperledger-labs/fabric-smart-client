/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// ForgedLenderSignatureCreateIOUView exists for the suite only. It runs CreateIOUView, but forwards
// the real lender identity to the approver with a lender FSC signature made by a freshly generated
// key. The approver must refuse it with "invalid lender FSC signature".
type ForgedLenderSignatureCreateIOUView struct {
	CreateIOUView
}

// Call runs the create with the forged lender FSC signature.
func (v *ForgedLenderSignatureCreateIOUView) Call(viewCtx view.Context) (any, error) {
	return v.create(viewCtx, true)
}

// ForgedLenderSignatureCreateIOUViewFactory builds a ForgedLenderSignatureCreateIOUView from its
// JSON input.
type ForgedLenderSignatureCreateIOUViewFactory struct{}

// NewView unmarshals in into a ForgedLenderSignatureCreateIOUView.
func (*ForgedLenderSignatureCreateIOUViewFactory) NewView(in []byte) (view.View, error) {
	v := &ForgedLenderSignatureCreateIOUView{}
	if err := json.Unmarshal(in, v); err != nil {
		return nil, errors.Wrap(err, "failed unmarshalling the create input")
	}

	return v, nil
}

// forgeSignature signs digest with a freshly generated ECDSA key, unrelated to the lender's real
// FSC identity.
func forgeSignature(digest [32]byte) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errors.Wrap(err, "failed generating a forged key")
	}
	// Hashed once more, as an FSC signer does with the message it signs.
	sum := sha256.Sum256(digest[:])
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return nil, errors.Wrap(err, "failed signing with the forged key")
	}

	return sig, nil
}
