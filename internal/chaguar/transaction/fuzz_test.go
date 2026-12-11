/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"testing"

	"github.com/Chaguar/common/api/applicationpb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	viewmock "github.com/hyperledger-labs/fabric-smart-client/platform/view/mock"
)

// This file fuzzes the decoders that read bytes another organization controls on Fabric-x:
// the proposal responses an endorsement collector receives and the envelopes a responder
// receives. Each target either fails or returns a value whose accessors don't panic.

// FuzzChaguarNewProposalResponseFromBytes fuzzes (*Manager).NewProposalResponseFromBytes,
// which parses the proposal responses an endorsement collector receives.
func FuzzChaguarNewProposalResponseFromBytes(f *testing.F) {
	tx, err := proto.Marshal(&applicationpb.Tx{Namespaces: []*applicationpb.TxNamespace{{NsId: "ns"}}})
	require.NoError(f, err)
	signature, err := marshalEndorsementsForProposalResponse([]*applicationpb.Endorsements{sampleNamespaceEndorsements("Org1MSP", "sig")})
	require.NoError(f, err)
	valid, err := proto.Marshal(&pb.ProposalResponse{
		Payload:     tx,
		Endorsement: &pb.Endorsement{Endorser: []byte("endorser"), Signature: signature},
		Response:    &pb.Response{Status: 200, Payload: []byte("tx1")},
	})
	require.NoError(f, err)

	f.Add(valid)
	f.Add([]byte(nil))
	f.Add([]byte(""))
	f.Add([]byte("not a protobuf message"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		pr, err := (&Manager{}).NewProposalResponseFromBytes(raw)
		if err != nil {
			return
		}
		_ = pr.Endorser()
		_ = pr.EndorserSignature()
		_ = pr.Payload()
		_ = pr.Results()
		_ = pr.ResponseStatus()
		_ = pr.ResponseMessage()
		_, err = pr.Bytes()
		require.NoError(t, err)
		fxpr, ok := pr.(*ProposalResponse)
		require.True(t, ok)
		_ = fxpr.PR()
		provider := &fdrivermock.VerifierProvider{}
		provider.GetVerifierReturns(&viewmock.Verifier{}, nil)
		_ = fxpr.VerifyEndorsement(provider)
	})
}

// FuzzChaguarUnpackEnvelopeFromBytes fuzzes UnpackEnvelopeFromBytes, which decodes the
// envelope a responder receives from another node.
func FuzzChaguarUnpackEnvelopeFromBytes(f *testing.F) {
	chdr, err := proto.Marshal(&cb.ChannelHeader{Type: int32(cb.HeaderType_MESSAGE), TxId: "tx1"})
	require.NoError(f, err)
	payload, err := proto.Marshal(&cb.Payload{Header: &cb.Header{ChannelHeader: chdr}, Data: []byte("results")})
	require.NoError(f, err)
	valid, err := proto.Marshal(&cb.Envelope{Payload: payload})
	require.NoError(f, err)
	headerless, err := proto.Marshal(&cb.Envelope{Payload: []byte{}})
	require.NoError(f, err)

	f.Add(valid)
	f.Add(headerless)
	f.Add([]byte(nil))
	f.Add([]byte(""))
	f.Add([]byte("not a protobuf message"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		upe, typ, err := UnpackEnvelopeFromBytes(raw)
		if err != nil {
			return
		}
		require.Equal(t, int32(cb.HeaderType_MESSAGE), typ)
		_ = upe.ID()
	})
}
