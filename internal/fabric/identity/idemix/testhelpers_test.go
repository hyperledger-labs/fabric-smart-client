/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package idemix_test

import (
	"testing"

	msppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type malformedIdentity struct {
	name    string
	raw     []byte
	wantErr string
}

// malformedIdentities returns copies of the valid identity, each broken in one field.
func malformedIdentities(t *testing.T, valid []byte) []malformedIdentity {
	t.Helper()
	si := &msppb.SerializedIdentity{}
	require.NoError(t, proto.Unmarshal(valid, si))
	sIdemix := &msppb.SerializedIdemixIdentity{}
	require.NoError(t, proto.Unmarshal(si.IdBytes, sIdemix))

	return []malformedIdentity{
		{
			name:    "garbage outer proto",
			raw:     []byte("garbage"),
			wantErr: "failed to unmarshal to msp.SerializedIdentity{}",
		},
		{
			name:    "garbage IdBytes",
			raw:     mustMarshal(t, &msppb.SerializedIdentity{Mspid: "idemix", IdBytes: []byte("bad-bytes")}),
			wantErr: "could not deserialize a SerializedIdemixIdentity",
		},
		{
			name:    "missing NymX",
			raw:     wrapIdemix(t, &msppb.SerializedIdemixIdentity{NymY: []byte("nym-y")}),
			wantErr: "unable to deserialize idemix identity: pseudonym is invalid",
		},
		{
			name:    "invalid nym bytes",
			raw:     wrapIdemix(t, &msppb.SerializedIdemixIdentity{NymX: []byte("bad"), NymY: []byte("bad")}),
			wantErr: "failed to import nym public key",
		},
		{
			name:    "garbage OU",
			raw:     wrapIdemix(t, withField(sIdemix, func(s *msppb.SerializedIdemixIdentity) { s.Ou = []byte{0xff, 0xff, 0xff} })),
			wantErr: "cannot deserialize the OU of the identity",
		},
		{
			name:    "garbage Role",
			raw:     wrapIdemix(t, withField(sIdemix, func(s *msppb.SerializedIdemixIdentity) { s.Role = []byte{0xff, 0xff, 0xff} })),
			wantErr: "cannot deserialize the role of the identity",
		},
		{
			name:    "tampered proof",
			raw:     wrapIdemix(t, withField(sIdemix, func(s *msppb.SerializedIdemixIdentity) { s.Proof = []byte("tampered-proof") })),
			wantErr: "cannot deserialize, invalid identity",
		},
	}
}

// wrapIdemix marshals s into a SerializedIdentity of the "idemix" MSP.
func wrapIdemix(t *testing.T, s *msppb.SerializedIdemixIdentity) []byte {
	t.Helper()
	return mustMarshal(t, &msppb.SerializedIdentity{Mspid: "idemix", IdBytes: mustMarshal(t, s)})
}

func mustMarshal(t *testing.T, msg proto.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(msg)
	require.NoError(t, err)
	return raw
}

// withField returns a copy of s with mutate applied.
func withField(s *msppb.SerializedIdemixIdentity, mutate func(*msppb.SerializedIdemixIdentity)) *msppb.SerializedIdemixIdentity {
	c := proto.Clone(s).(*msppb.SerializedIdemixIdentity)
	mutate(c)
	return c
}
