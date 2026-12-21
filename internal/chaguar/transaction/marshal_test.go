/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"errors"
	"strings"
	"testing"

	"github.com/Chaguar/common/api/applicationpb"
	"github.com/Chaguar/common/api/msppb"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging/loggingtest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// TestCreateSCEnvelopeNoProposalResponses verifies that envelope creation fails
// when the transaction carries no proposal responses at all.
func TestCreateSCEnvelopeNoProposalResponses(t *testing.T) {
	t.Parallel()
	tx := &Transaction{
		TTxID: "tx1",
	}

	_, err := tx.createSCEnvelope()
	require.Error(t, err)
	require.Contains(t, err.Error(), "number of responses must be larger than 0")
}

// TestCreateSCEnvelopeInvalidBaseTransaction verifies that envelope creation fails
// when the first proposal response does not contain a valid serialized tx payload.
func TestCreateSCEnvelopeInvalidBaseTransaction(t *testing.T) {
	t.Parallel()
	tx := &Transaction{
		TTxID: "tx1",
		TProposalResponses: []*pb.ProposalResponse{
			{
				Payload: []byte("not-a-valid-protobuf-tx"),
				Endorsement: &pb.Endorsement{
					Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
						sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
					}),
				},
			},
		},
	}

	_, err := tx.createSCEnvelope()
	require.Error(t, err)
	require.Contains(t, err.Error(), "merge proposal response endorsements")
	require.Contains(t, err.Error(), "failed unmarshalling base tx")
}

// TestCreateSCEnvelopeMergeProposalResponsesPayloadMismatch verifies that
// envelope creation fails when proposal responses refer to different tx payloads.
func TestCreateSCEnvelopeMergeProposalResponsesPayloadMismatch(t *testing.T) {
	t.Parallel()
	tx1 := sampleTx("ns1", "key1", "value1")
	tx2 := sampleTx("ns1", "key2", "value2")

	rawTx1, err := proto.Marshal(tx1)
	require.NoError(t, err)

	rawTx2, err := proto.Marshal(tx2)
	require.NoError(t, err)

	resp1 := &pb.ProposalResponse{
		Payload: rawTx1,
		Endorsement: &pb.Endorsement{
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
			}),
		},
	}
	resp2 := &pb.ProposalResponse{
		Payload: rawTx2,
		Endorsement: &pb.Endorsement{
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				sampleNamespaceEndorsements("Org2MSP", "sig-org2"),
			}),
		},
	}

	tx := &Transaction{
		TTxID:              "tx1",
		TProposalResponses: []*pb.ProposalResponse{resp1, resp2},
	}

	_, err = tx.createSCEnvelope()
	require.Error(t, err)
	require.Contains(t, err.Error(), "merge proposal response endorsements")
	require.Contains(t, err.Error(), "content mismatch")
}

// TestCreateSCEnvelopeSignerNotFound verifies that envelope creation fails
// after marshaling the merged tx if the signer service cannot provide a signer
// for the transaction creator.
func TestCreateSCEnvelopeSignerNotFound(t *testing.T) {
	t.Parallel()
	rawTx := mustRawTx(t, sampleTx("ns1", "key1", "value1"))

	resp := &pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				sampleNamespaceEndorsements("Org1MSP", "sig-org1"),
			}),
		},
	}

	fakeFNS := &fdrivermock.FabricNetworkService{}
	fakeSignerService := &vmock.SigService{}

	fakeFNS.SignerServiceReturns(fakeSignerService)
	fakeSignerService.GetSignerReturns(nil, errors.New("boom"))

	tx := &Transaction{
		TTxID:              "tx1",
		TNonce:             []byte("nonce"),
		TCreator:           view.Identity([]byte("creator")),
		TChannel:           "testchannel",
		TProposalResponses: []*pb.ProposalResponse{resp},
		fns:                fakeFNS,
	}

	_, err := tx.createSCEnvelope()
	require.Error(t, err)
	require.Contains(t, err.Error(), "signer not found")
	require.Contains(t, err.Error(), "creating tx envelope for ordering")
}

// TestCreateSCEnvelopeSuccess verifies the happy path:
// proposal responses are merged, the merged tx is marshaled, and the envelope
// is created and signed successfully. The SignatureHeader.Creator in the resulting
// envelope must use the cert-ID (cached identity) format.
func TestCreateSCEnvelopeSuccess(t *testing.T) { //nolint:paralleltest // swaps the package logger
	l, logs := loggingtest.NewTestLogger(t)
	old := logger
	logger = l
	t.Cleanup(func() { logger = old })
	rawTx := mustRawTx(t, sampleTx("ns1", "key1", "secret-value"))

	resp1 := endorsedResponse(t, rawTx, "Org2MSP", "sig-org2")
	resp2 := endorsedResponse(t, rawTx, "Org1MSP", "sig-org1")

	fakeFNS := &fdrivermock.FabricNetworkService{}
	fakeSignerService := &vmock.SigService{}
	fakeSigner := &vmock.Signer{}
	fakeChannel := &fdrivermock.Channel{}
	fakeMembership := newSHA256CertIDs()

	fakeFNS.SignerServiceReturns(fakeSignerService)
	fakeSignerService.GetSignerReturns(fakeSigner, nil)
	fakeSigner.SignReturns([]byte("envelope-signature"), nil)
	fakeChannel.ChannelMembershipReturns(fakeMembership)
	fakeFNS.ChannelReturns(fakeChannel, nil)

	_, creatorBytes := mustSerializedIdentityWithRealCert(t, "Org1MSP")

	tx := &Transaction{
		TTxID:              "tx1",
		TNonce:             []byte("nonce"),
		TCreator:           view.Identity(creatorBytes),
		TChannel:           "testchannel",
		TProposalResponses: []*pb.ProposalResponse{resp1, resp2},
		fns:                fakeFNS,
	}

	env, err := tx.createSCEnvelope()
	require.NoError(t, err)
	require.NotNil(t, env)
	joined := strings.Join(logs.Messages(), "\n")
	require.NotContains(t, joined, "secret-value")
	require.NotContains(t, joined, logging.Base64([]byte("secret-value")).String())

	require.Equal(t, 1, fakeFNS.SignerServiceCallCount())
	require.Equal(t, 1, fakeSignerService.GetSignerCallCount())
	require.Equal(t, 1, fakeSigner.SignCallCount())

	// verify the Creator in the envelope's SignatureHeader uses cert-ID format
	var payload cb.Payload
	require.NoError(t, proto.Unmarshal(env.Payload, &payload))
	var sigHeader cb.SignatureHeader
	require.NoError(t, proto.Unmarshal(payload.Header.SignatureHeader, &sigHeader))
	var creator msppb.Identity
	require.NoError(t, proto.Unmarshal(sigHeader.Creator, &creator))
	require.NotEmpty(t, creator.GetCertificateId())
	require.Empty(t, creator.GetCertificate())
}

func mustRawTx(t *testing.T, tx *applicationpb.Tx) []byte {
	t.Helper()

	raw, err := proto.Marshal(tx)
	require.NoError(t, err)
	return raw
}

// endorsedResponse returns a proposal response for rawTx from a new endorser of
// mspID, whose endorsement claims that endorser's identity.
func endorsedResponse(t *testing.T, rawTx []byte, mspID, sig string) *pb.ProposalResponse {
	t.Helper()
	endorser, identity := mustEndorserAndIdentity(t, mspID)
	return &pb.ProposalResponse{
		Payload: rawTx,
		Endorsement: &pb.Endorsement{
			Endorser: endorser,
			Signature: mustSerializedEndorsements(t, []*applicationpb.Endorsements{
				namespaceEndorsementWithIdentity(identity, sig),
			}),
		},
	}
}

// A response whose endorsement claims another endorser of the same MSP never
// reaches an envelope, also when it follows an honest response of that MSP and
// the merge, which keeps one endorsement per MSP, would drop it.
func TestCreateSCEnvelopeRejectsMislabelledEndorsement(t *testing.T) {
	t.Parallel()
	tx, _ := envelopeReadyTx(t)
	_, other := mustEndorserAndIdentity(t, "Org1MSP")
	mislabelled := endorsedResponse(t, tx.TProposalResponses[0].GetPayload(), "Org1MSP", "sig-org1")
	mislabelled.Endorsement.Signature = mustSerializedEndorsements(t, []*applicationpb.Endorsements{
		namespaceEndorsementWithIdentity(other, "sig-org1"),
	})
	tx.TProposalResponses = append(tx.TProposalResponses, mislabelled)

	_, err := tx.createSCEnvelope()
	require.ErrorContains(t, err, "endorsement in response 1 claims [Org1MSP:"+other.GetCertificateId()+"], not its endorser [Org1MSP:")
}

// envelopeReadyTx returns a transaction that createSCEnvelope can assemble, wired to a
// network service whose channel resolves to one with an X.509 channel membership.
func envelopeReadyTx(t *testing.T) (*Transaction, *fdrivermock.FabricNetworkService) {
	t.Helper()

	resp := endorsedResponse(t, mustRawTx(t, sampleTx("ns1", "key1", "value1")), "Org1MSP", "sig-org1")

	fakeSigner := &vmock.Signer{}
	fakeSigner.SignReturns([]byte("envelope-signature"), nil)
	fakeFNS, _ := fnsWithSigner(fakeSigner, nil)
	fakeChannel := &fdrivermock.Channel{}
	fakeChannel.ChannelMembershipReturns(newSHA256CertIDs())
	fakeFNS.ChannelReturns(fakeChannel, nil)

	_, creatorBytes := mustSerializedIdentityWithRealCert(t, "Org1MSP")

	return &Transaction{
		TTxID:              "tx1",
		TNonce:             []byte("nonce"),
		TCreator:           view.Identity(creatorBytes),
		TChannel:           "testchannel",
		TProposalResponses: []*pb.ProposalResponse{resp},
		fns:                fakeFNS,
	}, fakeFNS
}

func TestCreateSCEnvelopeChannelErrors(t *testing.T) {
	t.Parallel()

	idemixErr := errors.New("channel configuration not loaded")
	tests := []struct {
		name          string
		channel       driver.Channel
		channelErr    error
		expectedError string
	}{
		{
			name:          "channel lookup fails",
			channelErr:    errors.New("boom"),
			expectedError: "get channel [testchannel]",
		},
		{
			name: "nil channel membership",
			channel: func() driver.Channel {
				ch := &fdrivermock.Channel{}
				ch.NameReturns("testchannel")
				return ch
			}(),
			expectedError: "channel membership of [testchannel] does not compute certificate IDs",
		},
		{
			name: "idemix lookup fails",
			channel: func() driver.Channel {
				cm := newSHA256CertIDs()
				cm.IsIdemixMSPReturns(false, idemixErr)
				ch := &fdrivermock.Channel{}
				ch.ChannelMembershipReturns(cm)
				return ch
			}(),
			expectedError: "converting creator to cached identity",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tx, fakeFNS := envelopeReadyTx(t)
			fakeFNS.ChannelReturns(tc.channel, tc.channelErr)

			env, err := tx.createSCEnvelope()
			require.ErrorContains(t, err, tc.expectedError)
			require.Nil(t, env)
		})
	}
}
