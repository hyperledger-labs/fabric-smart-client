/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// BenchmarkProvider compares the MSPs of curveCases: deriving a pseudonym
// identity, signing with it and verifying the signature.
// Run: go test -run '^$' -bench BenchmarkProvider -benchmem ./internal/fabric/identity/idemix/
func BenchmarkProvider(b *testing.B) {
	msg := []byte("hello world!!!")
	for _, tc := range curveCases {
		b.Run(tc.dir, func(b *testing.B) {
			p, _ := newCurveProvider(b, tc.dir)
			id, _, err := p.Identity(b.Context())
			require.NoError(b, err)
			signer, err := p.DeserializeSigner(id)
			require.NoError(b, err)
			verifier, err := p.DeserializeVerifier(id)
			require.NoError(b, err)
			sigma, err := signer.Sign(msg)
			require.NoError(b, err)

			b.Run("Identity", func(b *testing.B) {
				for b.Loop() {
					_, _, err := p.Identity(b.Context())
					require.NoError(b, err)
				}
			})
			b.Run("Sign", func(b *testing.B) {
				for b.Loop() {
					_, err := signer.Sign(msg)
					require.NoError(b, err)
				}
			})
			b.Run("Verify", func(b *testing.B) {
				for b.Loop() {
					require.NoError(b, verifier.Verify(msg, sigma))
				}
			})
		})
	}
}
