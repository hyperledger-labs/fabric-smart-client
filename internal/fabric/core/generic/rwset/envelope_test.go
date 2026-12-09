/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"testing"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
)

func TestUnpackEnvelopeFromBytesAndEnvelope(t *testing.T) {
	t.Parallel()

	results := []byte("rwset-bytes")
	env, _, chdr, creator, function, args := buildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, results)
	raw := mustMarshalProto(t, env)

	upe, err := UnpackEnvelopeFromBytes("test-network", raw)
	require.NoError(t, err)
	require.Equal(t, "test-network", upe.Network())
	require.Equal(t, chdr.ChannelId, upe.Channel())
	require.Equal(t, chdr.TxId, upe.ID())
	require.Equal(t, "mycc", upe.ChaincodeName)
	require.Equal(t, "v1", upe.ChaincodeVersion)
	require.Equal(t, creator, upe.Creator)
	require.Equal(t, results, upe.Results)
	fn, parsedArgs := upe.FunctionAndParameters()
	require.Equal(t, function, fn)
	require.Equal(t, args, parsedArgs)
	require.Len(t, upe.ProposalResponses, 1)

	upe2, err := UnpackEnvelope("test-network", env)
	require.NoError(t, err)
	require.Equal(t, upe.TxID, upe2.TxID)
	require.Equal(t, upe.NetworkID, upe2.NetworkID)
}

func TestUnpackEnvelopeErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("invalid envelope bytes", func(t *testing.T) {
		t.Parallel()
		_, err := UnpackEnvelopeFromBytes("test-network", []byte("not-proto"))
		require.Error(t, err)
	})

	t.Run("invalid envelope payload", func(t *testing.T) {
		t.Parallel()
		env := &cb.Envelope{Payload: []byte("not-payload")}
		_, err := UnpackEnvelope("test-network", env)
		require.Error(t, err)
	})

	t.Run("wrong header type", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := buildTestEnvelope(t, cb.HeaderType_CONFIG, []byte("rwset"))
		_, err := UnpackEnvelopeFromPayloadAndCHHeader("test-network", payl, chdr)
		require.Error(t, err)
		require.ErrorContains(t, err, "only EndorserClient Transactions are supported")
	})

	t.Run("invalid signature header bytes", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := buildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		payl.Header.SignatureHeader = []byte("bad-signature-header")
		_, err := UnpackEnvelopeFromPayloadAndCHHeader("test-network", payl, chdr)
		require.Error(t, err)
	})

	t.Run("invalid transaction bytes", func(t *testing.T) {
		t.Parallel()
		_, payl, chdr, _, _, _ := buildTestEnvelope(t, cb.HeaderType_ENDORSER_TRANSACTION, []byte("rwset"))
		payl.Data = []byte("bad-transaction")
		_, err := UnpackEnvelopeFromPayloadAndCHHeader("test-network", payl, chdr)
		require.Error(t, err)
	})

	t.Run("nil payload header", func(t *testing.T) {
		t.Parallel()
		raw := mustMarshalProto(t, &cb.Payload{Data: []byte("irrelevant")})
		_, err := UnpackEnvelope("test-network", &cb.Envelope{Payload: raw})
		require.Error(t, err)
		require.ErrorContains(t, err, "payload header is nil")
	})
}

// TestUnpackEnvelopeFromPayloadAndCHHeader_MalformedTransaction covers the panic risk
// flagged in https://github.com/hyperledger-labs/fabric-smart-client/issues/1896:
// UnpackEnvelopeFromPayloadAndCHHeader indexes/dereferences tx.Actions[0] and
// cis.ChaincodeSpec.Input.Args[0] without checking they are present. This is
// peer-supplied data reached from block processing (Committer.filterUnknownEnvelope),
// so each of these malformed shapes must yield an error, not a panic.
func TestUnpackEnvelopeFromPayloadAndCHHeader_MalformedTransaction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		actions []*pb.TransactionAction
		wantErr string
	}{
		{
			name:    "no actions",
			actions: []*pb.TransactionAction{},
			wantErr: "transaction has no actions",
		},
		{
			name: "nil action",
			actions: []*pb.TransactionAction{{
				Payload: buildActionPayload(t, buildValidCIS(), nil),
			}},
			wantErr: "has no action",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			payl, chdr := buildPayloadShell(t, cb.HeaderType_ENDORSER_TRANSACTION, buildTransactionData(t, tc.actions))
			_, err := UnpackEnvelopeFromPayloadAndCHHeader("test-network", payl, chdr)
			require.Error(t, err)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

// Fabric's committer only hashes the ChaincodeProposalPayload and never reads the
// invocation spec, so a VALID transaction may carry any spec, or one that does not
// parse. Its results must still be readable.
func TestUnpackEnvelopeFromPayloadAndCHHeader_FabricAcceptedInvocationSpec(t *testing.T) {
	t.Parallel()

	withCPP := func(t *testing.T, cpp []byte) []byte {
		t.Helper()
		return mustMarshalProto(t, &pb.ChaincodeActionPayload{ChaincodeProposalPayload: cpp, Action: buildValidEndorsedAction(t)})
	}
	withCIS := func(cis *pb.ChaincodeInvocationSpec) func(*testing.T) []byte {
		return func(t *testing.T) []byte { t.Helper(); return buildActionPayload(t, cis, buildValidEndorsedAction(t)) }
	}
	cases := []struct {
		name          string
		actionPayload func(*testing.T) []byte
		wantChaincode string
	}{
		{"empty args", withCIS(&pb.ChaincodeInvocationSpec{ChaincodeSpec: &pb.ChaincodeSpec{ChaincodeId: &pb.ChaincodeID{Name: "mycc"}, Input: &pb.ChaincodeInput{}}}), "mycc"},
		{"nil chaincode id", withCIS(&pb.ChaincodeInvocationSpec{ChaincodeSpec: &pb.ChaincodeSpec{Input: &pb.ChaincodeInput{Args: [][]byte{[]byte("invoke")}}}}), ""},
		{"nil input", withCIS(&pb.ChaincodeInvocationSpec{ChaincodeSpec: &pb.ChaincodeSpec{ChaincodeId: &pb.ChaincodeID{Name: "mycc"}}}), "mycc"},
		{"nil chaincode spec", withCIS(&pb.ChaincodeInvocationSpec{}), ""},
		{"bad invocation spec", func(t *testing.T) []byte {
			t.Helper()
			return withCPP(t, mustMarshalProto(t, &pb.ChaincodeProposalPayload{Input: []byte("invalid")}))
		}, ""},
		{"bad chaincode proposal payload", func(t *testing.T) []byte { t.Helper(); return withCPP(t, []byte("invalid")) }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			actions := []*pb.TransactionAction{{Payload: tc.actionPayload(t)}}
			payl, chdr := buildPayloadShell(t, cb.HeaderType_ENDORSER_TRANSACTION, buildTransactionData(t, actions))
			var (
				upe *UnpackedEnvelope
				err error
			)
			require.NotPanics(t, func() { upe, err = UnpackEnvelopeFromPayloadAndCHHeader("test-network", payl, chdr) })
			require.NoError(t, err)
			require.Equal(t, []byte("results"), upe.Results)
			require.Equal(t, tc.wantChaincode, upe.ChaincodeName)
		})
	}
}
