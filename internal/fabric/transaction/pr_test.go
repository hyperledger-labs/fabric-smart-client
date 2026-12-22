/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction_test

import (
	"testing"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/transaction"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
)

func createValidProposalResponse(tb testing.TB) *pb.ProposalResponse { //nolint:unparam
	tb.Helper()

	ccAction := &pb.ChaincodeAction{
		Results: []byte("results"),
	}
	ccActionBytes, err := proto.Marshal(ccAction)
	require.NoError(tb, err)

	prp := &pb.ProposalResponsePayload{
		Extension: ccActionBytes,
	}
	prpBytes, err := proto.Marshal(prp)
	require.NoError(tb, err)

	return &pb.ProposalResponse{
		Payload: prpBytes,
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "OK",
		},
	}
}

func TestProposalResponse(t *testing.T) {
	t.Parallel()
	pr := createValidProposalResponse(t)

	// Test NewProposalResponseFromResponse
	tpr, err := transaction.NewProposalResponseFromResponse(pr)
	require.NoError(t, err)
	require.NotNil(t, tpr)

	require.Equal(t, []byte("endorser"), tpr.Endorser())
	require.Equal(t, []byte("signature"), tpr.EndorserSignature())
	require.Equal(t, pr.Payload, tpr.Payload())
	require.Equal(t, []byte("results"), tpr.Results())
	require.Equal(t, pr, tpr.PR())
	require.Equal(t, int32(200), tpr.ResponseStatus())
	require.Equal(t, "OK", tpr.ResponseMessage())

	b, err := tpr.Bytes()
	require.NoError(t, err)
	require.NotEmpty(t, b)

	// Test VerifyEndorsement
	mockVerifier := &vmock.Verifier{}
	mockVerifier.VerifyReturns(nil)
	mockProvider := &fdrivermock.VerifierProvider{}
	mockProvider.GetVerifierReturns(mockVerifier, nil)

	err = tpr.VerifyEndorsement(mockProvider)
	require.NoError(t, err)
	require.Equal(t, 1, mockProvider.GetVerifierCallCount())
	require.Equal(t, []byte("endorser"), []byte(mockProvider.GetVerifierArgsForCall(0)))

	require.Equal(t, 1, mockVerifier.VerifyCallCount())
	expectedMsg := append(append([]byte{}, pr.Payload...), []byte("endorser")...)
	msg, sig := mockVerifier.VerifyArgsForCall(0)
	require.Equal(t, expectedMsg, msg)
	require.Equal(t, []byte("signature"), sig)

	// Test VerifyEndorsement Error
	mockProvider.GetVerifierReturns(nil, contextError("verifier error"))
	err = tpr.VerifyEndorsement(mockProvider)
	require.ErrorContains(t, err, "failed getting verifier")
}

func TestProposalResponse_Errors(t *testing.T) {
	t.Parallel()
	// Test empty payload
	pr := &pb.ProposalResponse{
		Payload: []byte("invalid payload"),
	}
	_, err := transaction.NewProposalResponseFromResponse(pr)
	require.ErrorContains(t, err, "GetProposalResponsePayload error")

	// Test NewProposalResponseFromBytes error
	_, err = transaction.NewProposalResponseFromBytes([]byte("invalid bytes"))
	require.Error(t, err)

	// Valid bytes
	validPr := createValidProposalResponse(t)
	b, err := proto.Marshal(validPr)
	require.NoError(t, err)

	tpr, err := transaction.NewProposalResponseFromBytes(b)
	require.NoError(t, err)
	require.Equal(t, int32(200), tpr.ResponseStatus())

	// Test invalid extension
	prp := &pb.ProposalResponsePayload{
		Extension: []byte("invalid extension"),
	}
	prpBytes, err := proto.Marshal(prp)
	require.NoError(t, err)

	prInvalidExt := &pb.ProposalResponse{
		Payload: prpBytes,
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "OK",
		},
	}
	_, err = transaction.NewProposalResponseFromResponse(prInvalidExt)
	require.Error(t, err)
}

// TestProposalResponseNilEndorsementAndResponse verifies that the accessors and
// VerifyEndorsement return zero values or a normal error, instead of
// panicking, when a well-formed proposal response omits Endorsement and/or
// Response.
func TestProposalResponseNilEndorsementAndResponse(t *testing.T) {
	t.Parallel()
	pr := createValidProposalResponse(t)
	pr.Endorsement = nil
	pr.Response = nil

	tpr, err := transaction.NewProposalResponseFromResponse(pr)
	require.NoError(t, err)

	require.NotPanics(t, func() {
		require.Nil(t, tpr.Endorser())
		require.Nil(t, tpr.EndorserSignature())
		require.Equal(t, int32(0), tpr.ResponseStatus())
		require.Empty(t, tpr.ResponseMessage())
	})

	mockProvider := &fdrivermock.VerifierProvider{}
	mockProvider.GetVerifierReturns(nil, contextError("unknown identity"))

	var verifyErr error
	require.NotPanics(t, func() {
		verifyErr = tpr.VerifyEndorsement(mockProvider)
	})
	require.ErrorContains(t, verifyErr, "failed getting verifier")
	require.Equal(t, 1, mockProvider.GetVerifierCallCount())
}

// Helper to create errors
type contextError string

func (e contextError) Error() string { return string(e) }

func TestProposalResponse_Endorses(t *testing.T) {
	t.Parallel()

	raw := createValidProposalResponse(t)
	prp := &pb.ProposalResponsePayload{
		ProposalHash: []byte("hash-tx1"),
		Extension:    mustMarshal(t, &pb.ChaincodeAction{Results: []byte("rwset")}),
	}
	raw.Payload = mustMarshal(t, prp)
	pr, err := transaction.NewProposalResponseFromResponse(raw)
	require.NoError(t, err)

	sp1 := &fdrivermock.SignedProposal{}
	sp1.ProposalHashReturns([]byte("hash-tx1"))
	tx1 := &fdrivermock.Transaction{}
	tx1.SignedProposalReturns(sp1)
	require.NoError(t, pr.Endorses(tx1))
	require.NoError(t, fabric.NewProposalResponse(pr).Endorses(fabric.NewTransaction(nil, tx1)))

	sp2 := &fdrivermock.SignedProposal{}
	sp2.ProposalHashReturns([]byte("hash-tx2"))
	tx2 := &fdrivermock.Transaction{}
	tx2.SignedProposalReturns(sp2)
	require.ErrorContains(t, pr.Endorses(tx2), "does not endorse the signed proposal")
	require.ErrorContains(t, fabric.NewProposalResponse(pr).Endorses(fabric.NewTransaction(nil, tx2)), "does not endorse the signed proposal")
}

func TestNewProposalResponseFromResponse_EmptyPayloadFields(t *testing.T) {
	t.Parallel()
	withExtension := func(t *testing.T, ext []byte) *pb.ProposalResponse {
		t.Helper()
		pr := createValidProposalResponse(t)
		pr.Payload = mustMarshal(t, &pb.ProposalResponsePayload{Extension: ext})
		return pr
	}
	tests := []struct {
		name    string
		ext     []byte
		wantErr string
	}{
		{name: "no extension", ext: nil, wantErr: "empty pRespPayload.Extension"},
		{name: "no results", ext: mustMarshal(t, &pb.ChaincodeAction{Response: &pb.Response{Status: 200}}), wantErr: "empty results"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr, err := transaction.NewProposalResponseFromResponse(withExtension(t, tc.ext))
			require.EqualError(t, err, tc.wantErr)
			require.Nil(t, pr)
		})
	}
}
