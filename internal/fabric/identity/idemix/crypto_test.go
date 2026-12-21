/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix

import (
	"testing"

	"github.com/IBM/mathlib"
	"github.com/stretchr/testify/require"
)

type dummyKVS struct{}

func (*dummyKVS) Put(_ string, _ any) error { return nil }
func (*dummyKVS) Get(_ string, _ any) error { return nil }

func TestNewBCCSP(t *testing.T) {
	t.Parallel()

	// Supported curves
	curves := []math.CurveID{
		math.FP256BN_AMCL,
		math.BN254,
		math.FP256BN_AMCL_MIRACL,
		math.BLS12_381,
		math.BLS12_377_GURVY,
		math.BLS12_381_GURVY,
		math.BLS12_381_BBS,
		math.BLS12_381_BBS_GURVY,
	}

	for _, curveID := range curves {
		bccsp, err := NewBCCSP(curveID)
		require.NoError(t, err)
		require.NotNil(t, bccsp)
	}

	// Unsupported curve
	bccsp, err := NewBCCSP(math.CurveID(len(math.Curves)))
	require.ErrorContains(t, err, "unsupported curve ID")
	require.Nil(t, bccsp)
}

func TestNewKSVBCCSP(t *testing.T) {
	t.Parallel()

	// Using dummyKVS
	kvs := &dummyKVS{}

	// Aries false
	bccsp, err := NewKSVBCCSP(kvs, math.FP256BN_AMCL, false)
	require.NoError(t, err)
	require.NotNil(t, bccsp)

	// Aries true
	bccspAries, err := NewKSVBCCSP(kvs, math.FP256BN_AMCL, true)
	require.NoError(t, err)
	require.NotNil(t, bccspAries)

	// Unsupported curve
	bccspInvalid, err := NewKSVBCCSP(kvs, math.CurveID(len(math.Curves)), false)
	require.ErrorContains(t, err, "unsupported curve ID")
	require.Nil(t, bccspInvalid)
}

func TestGetCurveAndTranslator(t *testing.T) {
	t.Parallel()

	curve, tr, err := GetCurveAndTranslator(math.BN254)
	require.NoError(t, err)
	require.NotNil(t, curve)
	require.NotNil(t, tr)

	curveInvalid, trInvalid, errInvalid := GetCurveAndTranslator(math.CurveID(len(math.Curves)))
	require.ErrorContains(t, errInvalid, "unsupported curve ID")
	require.Nil(t, curveInvalid)
	require.Nil(t, trInvalid)
}
