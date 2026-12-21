/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"github.com/IBM/idemix/bccsp"
	"github.com/IBM/idemix/bccsp/keystore"
	idemixcrypto "github.com/IBM/idemix/bccsp/schemes/dlog/crypto"
	"github.com/IBM/idemix/bccsp/schemes/dlog/crypto/translator/amcl"
	"github.com/IBM/idemix/bccsp/types"
	"github.com/IBM/mathlib"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// NewBCCSP returns an instance of the idemix BCCSP for the given curve
func NewBCCSP(curveID math.CurveID) (types.BCCSP, error) {
	curve, tr, err := GetCurveAndTranslator(curveID)
	if err != nil {
		return nil, err
	}
	cryptoProvider, err := idemix.New(&keystore.Dummy{}, curve, tr, true)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting crypto provider")
	}
	return cryptoProvider, nil
}

// NewKSVBCCSP returns an instance of the idemix BCCSP for the given curve and kvsStore
func NewKSVBCCSP(kvsStore keystore.KVS, curveID math.CurveID, aries bool) (types.BCCSP, error) {
	curve, tr, err := GetCurveAndTranslator(curveID)
	if err != nil {
		return nil, err
	}

	keyStore := &keystore.KVSStore{
		KVS:        kvsStore,
		Curve:      curve,
		Translator: tr,
	}

	var cryptoProvider types.BCCSP
	if aries {
		cryptoProvider, err = idemix.NewAries(keyStore, curve, tr, true)
	} else {
		cryptoProvider, err = idemix.New(keyStore, curve, tr, true)
	}
	if err != nil {
		return nil, errors.Wrap(err, "failed getting crypto provider")
	}

	return cryptoProvider, nil
}

// GetCurveAndTranslator returns the curve and the translator idemix uses for curveID.
func GetCurveAndTranslator(curveID math.CurveID) (*math.Curve, idemixcrypto.Translator, error) {
	switch curveID {
	case math.FP256BN_AMCL:
		curve := math.Curves[curveID]
		return curve, &amcl.Fp256bn{C: curve}, nil
	case math.FP256BN_AMCL_MIRACL:
		curve := math.Curves[curveID]
		return curve, &amcl.Fp256bnMiracl{C: curve}, nil
	case math.BN254, math.BLS12_377_GURVY, math.BLS12_381, math.BLS12_381_GURVY, math.BLS12_381_BBS, math.BLS12_381_BBS_GURVY:
		curve := math.Curves[curveID]
		return curve, &amcl.Gurvy{C: curve}, nil
	default:
		return nil, nil, errors.Errorf("unsupported curve ID: %d", curveID)
	}
}
