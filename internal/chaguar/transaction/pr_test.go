/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/msppb"
	fmsppb "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// mustEndorserAndIdentity generates a real self-signed certificate for mspID
// and returns both the serialized MSP identity (as used in
// peer.Endorsement.Endorser) and the corresponding cert-ID form msppb.Identity
// that VerifyEndorsement expects to see on a genuine EndorsementWithIdentity
// entry produced by that same endorser (see toEndorserIdentityWithCertID).
func mustEndorserAndIdentity(t *testing.T, mspID string) ([]byte, *msppb.Identity) {
	t.Helper()
	_, serialized := mustSerializedIdentityWithRealCert(t, mspID)
	identity, err := toEndorserIdentityWithCertID(view.Identity(serialized), newSHA256CertIDs())
	require.NoError(t, err)
	return serialized, identity
}

// namespaceEndorsementWithIdentity builds one namespace-level endorsement set
// containing a single endorsement entry carrying the given identity verbatim,
// for tests that need control over the exact claimed identity.
func namespaceEndorsementWithIdentity(identity *msppb.Identity, sig string) *applicationpb.Endorsements {
	return &applicationpb.Endorsements{
		EndorsementsWithIdentity: []*applicationpb.EndorsementWithIdentity{
			{
				Identity:    identity,
				Endorsement: []byte(sig),
			},
		},
	}
}

// TestNewProposalResponseFromResponse verifies that wrapping a protobuf proposal
// response preserves the underlying pointer.
func TestNewProposalResponseFromResponse(t *testing.T) {
	t.Parallel()
	rawPR := &pb.ProposalResponse{
		Payload: []byte("payload"),
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "ok",
			Payload: []byte("result"),
		},
	}

	pr, err := NewProposalResponseFromResponse(rawPR)
	require.NoError(t, err)
	require.Same(t, rawPR, pr.PR())
}

// TestNewProposalResponseFromBytes verifies the happy path for deserializing a
// protobuf proposal response from bytes.
func TestNewProposalResponseFromBytes(t *testing.T) {
	t.Parallel()
	rawPR := &pb.ProposalResponse{
		Payload: []byte("payload"),
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "ok",
			Payload: []byte("result"),
		},
	}

	raw, err := proto.Marshal(rawPR)
	require.NoError(t, err)

	pr, err := NewProposalResponseFromBytes(raw)
	require.NoError(t, err)
	require.True(t, proto.Equal(rawPR, pr.PR()))
}

// TestNewProposalResponseFromBytesInvalidProto verifies that invalid protobuf
// bytes are rejected.
func TestNewProposalResponseFromBytesInvalidProto(t *testing.T) {
	t.Parallel()
	_, err := NewProposalResponseFromBytes([]byte("not-a-protobuf"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "unmarshal proposal response")
}

// TestProposalResponseAccessors verifies the simple getters.
func TestProposalResponseAccessors(t *testing.T) {
	t.Parallel()
	rawPR := &pb.ProposalResponse{
		Payload: []byte("payload"),
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  201,
			Message: "accepted",
			Payload: []byte("result"),
		},
	}

	pr, err := NewProposalResponseFromResponse(rawPR)
	require.NoError(t, err)

	require.Equal(t, []byte("endorser"), pr.Endorser())
	require.Equal(t, []byte("payload"), pr.Payload())
	require.Equal(t, []byte("signature"), pr.EndorserSignature())
	require.Equal(t, []byte("payload"), pr.Results())
	require.Same(t, rawPR, pr.PR())
	require.Equal(t, int32(201), pr.ResponseStatus())
	require.Equal(t, "accepted", pr.ResponseMessage())
}

// TestProposalResponseAccessorsNilEndorsementAndResponse verifies that the
// accessors return zero values instead of panicking when a well-formed
// proposal response omits Endorsement and/or Response.
func TestProposalResponseAccessorsNilEndorsementAndResponse(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{Payload: []byte("payload")})
	require.NoError(t, err)

	require.NotPanics(t, func() {
		require.Nil(t, pr.Endorser())
		require.Nil(t, pr.EndorserSignature())
		require.Equal(t, int32(0), pr.ResponseStatus())
		require.Empty(t, pr.ResponseMessage())
	})
}

// TestVerifyEndorsementNilEndorsement verifies that VerifyEndorsement derives
// an empty endorser identity instead of panicking when Endorsement is nil.
func TestVerifyEndorsementNilEndorsement(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{Payload: []byte("payload")})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeProvider.GetVerifierReturns(nil, errors.New("unknown identity"))

	require.NotPanics(t, func() {
		err = pr.VerifyEndorsement(fakeProvider)
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "getting verifier")
	require.Equal(t, 1, fakeProvider.GetVerifierCallCount())
	require.Empty(t, fakeProvider.GetVerifierArgsForCall(0))
}

// TestProposalResponseBytes verifies that a wrapped proposal response can be
// marshaled back into protobuf bytes.
func TestProposalResponseBytes(t *testing.T) {
	t.Parallel()
	rawPR := &pb.ProposalResponse{
		Payload: []byte("payload"),
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: []byte("signature"),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "ok",
			Payload: []byte("result"),
		},
	}

	pr, err := NewProposalResponseFromResponse(rawPR)
	require.NoError(t, err)

	raw, err := pr.Bytes()
	require.NoError(t, err)

	decoded := &pb.ProposalResponse{}
	err = proto.Unmarshal(raw, decoded)
	require.NoError(t, err)
	require.True(t, proto.Equal(rawPR, decoded))
}

// TestVerifyEndorsement verifies the happy path:
// the verifier provider returns a verifier, the tx payload is valid, the number
// of endorsement sets matches the number of namespaces, and the verifier accepts
// each namespace signature.
func TestVerifyEndorsement(t *testing.T) {
	t.Parallel()
	txID := "tx1"
	tx := sampleTx("ns1", "key1", "value1")
	rawTx, err := proto.Marshal(tx)
	require.NoError(t, err)

	endorser, identity := mustEndorserAndIdentity(t, "Org1MSP")

	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				namespaceEndorsementWithIdentity(identity, "sig-org1"),
			}),
		},
		Response: &pb.Response{
			Status:  200,
			Message: "ok",
			Payload: []byte(txID),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)
	fakeVerifier.VerifyReturns(nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.NoError(t, err)

	require.Equal(t, 1, fakeProvider.GetVerifierCallCount())
	require.Equal(t, 1, fakeVerifier.VerifyCallCount())
}

// TestVerifyEndorsementGetVerifierFails verifies that verification fails when
// the provider cannot return a verifier for the endorser.
func TestVerifyEndorsementGetVerifierFails(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: []byte("payload"),
		Endorsement: &pb.Endorsement{
			Endorser: mustSerializedIdentity(t, "Org1MSP"),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeProvider.GetVerifierReturns(nil, errors.New("boom"))

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "getting verifier")
}

// An endorser that is not an X.509 identity, such as an Idemix one, is refused
// even when its signature verifies and its endorsement claims its MSP: a Chaguar
// endorsement names a certificate.
func TestVerifyEndorsementRejectsNonX509Endorser(t *testing.T) {
	t.Parallel()
	rawTx, err := proto.Marshal(sampleTx("ns1", "key1", "value1"))
	require.NoError(t, err)
	endorser, err := proto.Marshal(&fmsppb.SerializedIdentity{Mspid: "IdemixOrgMSP", IdBytes: []byte("idemix-identity")})
	require.NoError(t, err)
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				namespaceEndorsementWithIdentity(msppb.NewIdentity("IdemixOrgMSP", endorser), "sig-idemix"),
			}),
		},
		Response: &pb.Response{Payload: []byte("tx1")},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeProvider.GetVerifierReturns(&vmock.Verifier{}, nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.ErrorContains(t, err, "endorser of MSP [IdemixOrgMSP] is not an X.509 identity")
}

// TestVerifyEndorsementInvalidPayload verifies that verification fails when the
// proposal response payload is not a valid serialized tx.
func TestVerifyEndorsementInvalidPayload(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: []byte("not-a-valid-tx"),
		Endorsement: &pb.Endorsement{
			Endorser:  mustSerializedIdentity(t, "Org1MSP"),
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{}),
		},
		Response: &pb.Response{
			Payload: []byte("tx1"),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unmarshal proposal response payload")
}

// TestVerifyEndorsementInvalidSerializedEndorsements verifies that verification
// fails when the serialized endorsement container cannot be decoded.
func TestVerifyEndorsementInvalidSerializedEndorsements(t *testing.T) {
	t.Parallel()
	tx := sampleTx("ns1", "key1", "value1")
	rawTx, err := proto.Marshal(tx)
	require.NoError(t, err)

	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser:  mustSerializedIdentity(t, "Org1MSP"),
			Signature: []byte("not-json"),
		},
		Response: &pb.Response{
			Payload: []byte("tx1"),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unmarshal endorsement signatures")
}

// TestVerifyEndorsementNamespaceCountMismatch verifies that verification fails
// when the number of endorsement sets does not match the number of namespaces.
func TestVerifyEndorsementNamespaceCountMismatch(t *testing.T) {
	t.Parallel()
	tx := sampleTx("ns1", "key1", "value1")
	rawTx, err := proto.Marshal(tx)
	require.NoError(t, err)

	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser:  mustSerializedIdentity(t, "Org1MSP"),
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{}),
		},
		Response: &pb.Response{
			Payload: []byte("tx1"),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "mismatch number of signatures and namespaces")
}

// TestVerifyEndorsementMissingNamespaceEndorsement verifies that verification
// fails when a namespace has no endorsement items.
func TestVerifyEndorsementMissingNamespaceEndorsement(t *testing.T) {
	t.Parallel()
	txID := "tx1"
	tx := sampleTx("ns1", "key1", "value1")
	rawTx, err := proto.Marshal(tx)
	require.NoError(t, err)
	endorser, _ := mustEndorserAndIdentity(t, "Org1MSP")

	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				{},
			}),
		},
		Response: &pb.Response{
			Payload: []byte(txID),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "missing endorsement")
}

// TestVerifyEndorsementInvalidNamespaceSignature verifies that verification
// fails when the verifier rejects the namespace signature.
func TestVerifyEndorsementInvalidNamespaceSignature(t *testing.T) {
	t.Parallel()
	txID := "tx1"
	tx := sampleTx("ns1", "key1", "value1")
	rawTx, err := proto.Marshal(tx)
	require.NoError(t, err)

	endorser, identity := mustEndorserAndIdentity(t, "Org1MSP")

	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				namespaceEndorsementWithIdentity(identity, "sig-org1"),
			}),
		},
		Response: &pb.Response{
			Payload: []byte(txID),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}

	fakeProvider.GetVerifierReturns(fakeVerifier, nil)
	fakeVerifier.VerifyReturns(errors.New("bad signature"))

	err = pr.VerifyEndorsement(fakeProvider)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid namespace signature")
}

// TestVerifyEndorsementRejectsDifferentResults verifies that a response whose payload
// is not the tx its endorser signed is rejected: the signature is checked against the
// digest of the payload, so it does not verify.
func TestVerifyEndorsementRejectsDifferentResults(t *testing.T) {
	t.Parallel()
	txID := "tx1"
	signed, err := sampleTx("ns1", "key1", "value1").Namespaces[0].ASN1Marshal(txID, nil)
	require.NoError(t, err)
	rawOther, err := proto.Marshal(sampleTx("ns1", "key1", "other"))
	require.NoError(t, err)

	endorser, identity := mustEndorserAndIdentity(t, "Org1MSP")
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Payload: rawOther,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				namespaceEndorsementWithIdentity(identity, "sig-over-signed"),
			}),
		},
		Response: &pb.Response{Payload: []byte(txID)},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeVerifier := &vmock.Verifier{}
	fakeProvider.GetVerifierReturns(fakeVerifier, nil)
	// The verifier accepts only the endorser's signature over the tx it signed.
	fakeVerifier.VerifyCalls(func(digest, _ []byte) error {
		if string(digest) != string(signed) {
			return errors.New("bad signature")
		}
		return nil
	})

	err = pr.VerifyEndorsement(fakeProvider)
	require.ErrorContains(t, err, "invalid namespace signature")
}

// TestVerifyEndorsementRejectsEmptyResponse verifies that a response with no fields set,
// which NewProposalResponseFromBytes accepts from zero bytes, does not verify.
func TestVerifyEndorsementRejectsEmptyResponse(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromBytes(nil)
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeProvider.GetVerifierReturns(&vmock.Verifier{}, nil)

	require.Error(t, pr.VerifyEndorsement(fakeProvider))
}

// TestVerifyEndorsementRejectsNoNamespaces verifies that a well-formed response whose
// payload has no namespaces, and so no signature to check, does not verify.
func TestVerifyEndorsementRejectsNoNamespaces(t *testing.T) {
	t.Parallel()
	pr, err := NewProposalResponseFromResponse(&pb.ProposalResponse{
		Endorsement: &pb.Endorsement{
			Endorser:  []byte("endorser"),
			Signature: mustSerializedEndorsements(t, nil),
		},
	})
	require.NoError(t, err)

	fakeProvider := &fdrivermock.VerifierProvider{}
	fakeProvider.GetVerifierReturns(&vmock.Verifier{}, nil)

	require.ErrorContains(t, pr.VerifyEndorsement(fakeProvider), "has no namespaces")
}

// TestManagerRejectsGarbledProposalResponse verifies that the transaction manager, which
// parses the responses an endorsement collector receives, rejects bytes that are not a
// proposal response.
func TestManagerRejectsGarbledProposalResponse(t *testing.T) {
	t.Parallel()
	_, err := (&Manager{}).NewProposalResponseFromBytes([]byte("garbled"))
	require.ErrorContains(t, err, "unmarshal proposal response")
}

// TestMarshalAndUnmarshalEndorsementsForProposalResponse verifies the happy path:
// endorsements are marshaled into the proposal-response representation and then
// unmarshaled back without losing content.
func TestMarshalAndUnmarshalEndorsementsForProposalResponse(t *testing.T) {
	t.Parallel()
	endorsements := []*applicationpb.Endorsements{
		sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
		sampleNamespaceEndorsements("Org2MSP", "sig-org2"),
	}

	raw, err := marshalEndorsementsForProposalResponse(endorsements)
	require.NoError(t, err)
	require.NotEmpty(t, raw)

	result, err := unmarshalEndorsementsFromProposalResponse(raw)
	require.NoError(t, err)
	require.Len(t, result, 2)
	require.True(t, proto.Equal(endorsements[0], result[0]))
	require.True(t, proto.Equal(endorsements[1], result[1]))
}

// TestMarshalEndorsementsForProposalResponseNilEntry verifies that a nil
// endorsement entry is serialized as a nil raw item in the JSON array.
func TestMarshalEndorsementsForProposalResponseNilEntry(t *testing.T) {
	t.Parallel()
	endorsements := []*applicationpb.Endorsements{
		sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
		nil,
	}

	raw, err := marshalEndorsementsForProposalResponse(endorsements)
	require.NoError(t, err)
	require.NotEmpty(t, raw)

	var rawItems [][]byte
	err = json.Unmarshal(raw, &rawItems)
	require.NoError(t, err)
	require.Len(t, rawItems, 2)
	require.NotNil(t, rawItems[0])
	require.Nil(t, rawItems[1])
}

// TestUnmarshalEndorsementsFromProposalResponseNilEntry verifies that a nil
// serialized endorsement entry is converted into an empty endorsements object.
func TestUnmarshalEndorsementsFromProposalResponseNilEntry(t *testing.T) {
	t.Parallel()
	raw := mustSerializedEndorsements(t, []*applicationpb.Endorsements{
		sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
		nil,
	})

	result, err := unmarshalEndorsementsFromProposalResponse(raw)
	require.NoError(t, err)
	require.Len(t, result, 2)
	require.True(t, proto.Equal(sampleNamespaceEndorsements("Org1MSP", "sig-org1"), result[0]))
	require.NotNil(t, result[1])
	require.Empty(t, result[1].GetEndorsementsWithIdentity())
}

// TestUnmarshalEndorsementsFromProposalResponseEmptyBytes verifies that an
// empty raw protobuf entry is treated as an empty endorsements object.
func TestUnmarshalEndorsementsFromProposalResponseEmptyBytes(t *testing.T) {
	t.Parallel()
	rawItems := [][]byte{
		{},
	}

	raw, err := json.Marshal(rawItems)
	require.NoError(t, err)

	result, err := unmarshalEndorsementsFromProposalResponse(raw)
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.NotNil(t, result[0])
	require.Empty(t, result[0].GetEndorsementsWithIdentity())
}

// TestUnmarshalEndorsementsFromProposalResponseInvalidJSON verifies that
// invalid JSON input is rejected.
func TestUnmarshalEndorsementsFromProposalResponseInvalidJSON(t *testing.T) {
	t.Parallel()
	_, err := unmarshalEndorsementsFromProposalResponse([]byte("not-json"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "unmarshal serialized endorsements")
}

// TestUnmarshalEndorsementsFromProposalResponseInvalidProto verifies that
// invalid protobuf bytes inside the JSON array are rejected.
func TestUnmarshalEndorsementsFromProposalResponseInvalidProto(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal([][]byte{
		[]byte("not-a-protobuf"),
	})
	require.NoError(t, err)

	_, err = unmarshalEndorsementsFromProposalResponse(raw)
	require.Error(t, err)
	require.Contains(t, err.Error(), "unmarshal endorsement at index 0")
}

func mustSerializedIdentity(t *testing.T, mspID string) []byte {
	t.Helper()

	raw, err := proto.Marshal(&fmsppb.SerializedIdentity{
		Mspid:   mspID,
		IdBytes: []byte("cert-bytes"),
	})
	require.NoError(t, err)
	return raw
}
