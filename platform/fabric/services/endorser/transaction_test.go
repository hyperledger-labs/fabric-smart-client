/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endorser

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	fdrivermock "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/mock"
	vmock "github.com/hyperledger-labs/fabric-smart-client/internal/view/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

func TestTransaction(t *testing.T) {
	t.Parallel()
	fakeFNS := &fdrivermock.FabricNetworkService{}
	fakeFNS.NameReturns("net1")
	fakeTx := &fdrivermock.Transaction{}

	fns := fabric.NewNetworkService(nil, fakeFNS, "net1")
	ft := fabric.NewTransaction(fns, fakeTx)
	et := &Transaction{
		Transaction: ft,
	}

	// Test Simple Getters
	fakeTx.IDReturns("tx1")
	require.Equal(t, "tx1", et.ID())
	fakeTx.NetworkReturns("net1")
	require.Equal(t, "net1", et.Network())
	fakeTx.ChannelReturns("ch1")
	require.Equal(t, "ch1", et.Channel())

	// Test Parameters
	fakeTx.FunctionReturns("func")
	fakeTx.ParametersReturns([][]byte{[]byte("p1"), []byte("p2")})
	f, p := et.FunctionAndParameters()
	require.Equal(t, "func", f)
	require.Equal(t, []string{"p1", "p2"}, p)

	require.Equal(t, []byte("p1"), et.Parameters()[0])

	et.AppendParameter([]byte("p3"))
	require.Equal(t, 1, fakeTx.AppendParameterCallCount())

	fakeTx.SetParameterAtReturns(nil)
	err := et.SetParameterAt(0, []byte("p1-new"))
	require.NoError(t, err)
	require.Equal(t, 1, fakeTx.SetParameterAtCallCount())

	// Test Proposal
	fakeTx.ChaincodeReturns("cc1")
	fakeTx.ChaincodeVersionReturns("v1")
	cc, ver := et.Chaincode()
	require.Equal(t, "cc1", cc)
	require.Equal(t, "v1", ver)

	proposal := driver.ProposalSpec{Chaincode: "cc1", Version: "v1", Function: "func", Params: []string{"p1"}}
	et.SetProposal(proposal)
	require.Equal(t, proposal, fakeTx.SetProposalArgsForCall(0))

	// Test RWSet
	fakeRWS := &fdrivermock.RWSet{}
	fakeTx.GetRWSetReturns(fakeRWS, nil)
	rws, err := et.RWSet(t.Context())
	require.NoError(t, err)
	require.NotNil(t, rws)

	fakeRWS.BytesReturns([]byte("results"), nil)
	res, _ := et.Results(t.Context())
	require.Equal(t, []byte("results"), res)

	// Test Bytes
	fakeTx.BytesReturns([]byte("bytes"), nil)
	b, _ := et.Bytes()
	require.Equal(t, []byte("bytes"), b)

	fakeTx.BytesNoTransientReturns([]byte("bytes-nt"), nil)
	bnt, _ := et.BytesNoTransient()
	require.Equal(t, []byte("bytes-nt"), bnt)

	// Test Creator
	fakeTx.CreatorReturns([]byte("creator"))
	require.Equal(t, []byte("creator"), []byte(et.Creator()))

	// Test Endorsements
	fakeTx.EndorseReturns(nil)
	require.NoError(t, et.Endorse(t.Context()))

	fakeTx.EndorseWithIdentityReturns(nil)
	require.NoError(t, et.EndorseWithIdentity(t.Context(), []byte("id1")))

	fakeTx.EndorseProposalReturns(nil)
	require.NoError(t, et.EndorseProposal(t.Context()))

	fakeTx.EndorseProposalResponseWithIdentityReturns(nil)
	require.NoError(t, et.EndorseProposalResponseWithIdentity(t.Context(), []byte("id1")))

	// Test Proposal Responses
	fakeTx.ProposalResponseReturns([]byte("pr"), nil)
	pr, _ := et.ProposalResponse()
	require.Equal(t, []byte("pr"), pr)

	fakePR := &fdrivermock.ProposalResponse{}
	fakeTx.AppendProposalResponseReturns(nil)
	require.NoError(t, et.AppendProposalResponse(fabric.NewProposalResponse(fakePR)))

	fakeTx.ProposalResponsesReturns([]driver.ProposalResponse{fakePR}, nil)
	prs, _ := et.ProposalResponses()
	require.Len(t, prs, 1)

	// ProposalResponses error
	fakeTx.ProposalResponsesReturns(nil, fmt.Errorf("err"))
	_, err = et.ProposalResponses()
	require.Error(t, err)
	fakeTx.ProposalResponsesReturns([]driver.ProposalResponse{fakePR}, nil)

	// Test Signature & Namespaces
	fakePR.EndorserReturns([]byte("alice"))
	fakePR.EndorserSignatureReturns([]byte("sig1"))

	sig, _ := et.GetSignatureOf([]byte("alice"))
	require.Equal(t, []byte("sig1"), sig)

	// Party not found
	sig, err = et.GetSignatureOf([]byte("bob"))
	require.NoError(t, err)
	require.Nil(t, sig)

	fakeRWS.NamespacesReturns([]string{"ns1", "ns2"})
	fakeTx.GetRWSetReturns(fakeRWS, nil)
	ns, err := et.Namespaces(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2, ns.Count())

	// RWSet failure
	fakeTx.GetRWSetReturns(nil, fmt.Errorf("err"))
	_, err = et.Namespaces(t.Context())
	require.ErrorContains(t, err, "failed getting rw set")

	// Test Results error
	fakeTx.GetRWSetReturns(nil, fmt.Errorf("err"))
	_, err = et.Results(t.Context())
	require.Error(t, err)
	fakeTx.GetRWSetReturns(fakeRWS, nil)

	// Test Transient
	fakeTx.TransientReturns(driver.TransientMap{"k": []byte("v")})
	require.NoError(t, et.SetTransient("k", []byte("v")))
	require.Equal(t, []byte("v"), et.GetTransient("k"))

	fakeTx.TransientReturns(driver.TransientMap{"ks": []byte("\"vs\"")})
	require.NoError(t, et.SetTransientState("ks", "vs"))
	var vs string
	require.NoError(t, et.GetTransientState("ks", &vs))
	require.Equal(t, "vs", vs)
	require.True(t, et.ExistsTransientState("ks"))

	// Test FabricNetworkService
	require.NotNil(t, et.FabricNetworkService())

	// Test AppendVerifierProvider
	et.AppendVerifierProvider(nil)

	// Test Envelope
	fakeTx.EnvelopeReturns(nil, nil)
	env, _ := et.Envelope()
	require.NotNil(t, env)

	// Test SignedProposal
	fakeTx.SignedProposalReturns(nil)
	sp := et.SignedProposal()
	require.NotNil(t, sp)

	fakeTx.SetFromBytesReturns(nil)
	require.NoError(t, et.SetFromBytes([]byte("raw")))

	fakeTx.SetFromEnvelopeBytesReturns(nil)
	require.NoError(t, et.SetFromEnvelopeBytes([]byte("raw")))

	et.Close()
	require.Equal(t, 1, fakeTx.CloseCallCount())
}

// signedResponse returns a proposal response by endorser whose signature is sig.
// VerifyEndorsement resolves the endorser's verifier through the passed provider,
// as the real implementation does.
func signedResponse(endorser, sig string) *fdrivermock.ProposalResponse {
	pr := &fdrivermock.ProposalResponse{}
	pr.EndorserReturns([]byte(endorser))
	pr.EndorserSignatureReturns([]byte(sig))
	pr.VerifyEndorsementCalls(func(p driver.VerifierProvider) error {
		v, err := p.GetVerifier([]byte(endorser))
		if err != nil {
			return err
		}
		return v.Verify(nil, []byte(sig))
	})
	return pr
}

// verifierAccepting returns a verifier that accepts only the signature good.
func verifierAccepting(good string) *vmock.Verifier {
	v := &vmock.Verifier{}
	v.VerifyCalls(func(_, sig []byte) error {
		if string(sig) != good {
			return errors.New("invalid signature")
		}
		return nil
	})
	return v
}

func TestHasBeenEndorsedBy(t *testing.T) {
	t.Parallel()

	// A genuine signature by bob over another transaction's payload.
	replayed := signedResponse("bob", "good")
	replayed.PayloadReturns([]byte("another transaction"))

	for _, tc := range []struct {
		name       string
		responses  []driver.ProposalResponse
		mspErr     error
		txProvider bool
		parties    []string
		wantErr    string
	}{
		{name: "signed", responses: []driver.ProposalResponse{signedResponse("alice", "good")}, parties: []string{"alice"}},
		{
			name:      "all parties signed",
			responses: []driver.ProposalResponse{signedResponse("alice", "good"), signedResponse("bob", "good")},
			parties:   []string{"alice", "bob"},
		},
		{
			name:       "signed, verified by the transaction's provider",
			responses:  []driver.ProposalResponse{signedResponse("alice", "good")},
			mspErr:     errors.New("unknown to msp"),
			txProvider: true,
			parties:    []string{"alice"},
		},
		{
			name:      "forged signature",
			responses: []driver.ProposalResponse{signedResponse("alice", "not-a-signature")},
			parties:   []string{"alice"},
			wantErr:   "signature of party [" + view.Identity("alice").String() + "] does not verify: invalid signature",
		},
		{
			name:      "no verifier for endorser",
			responses: []driver.ProposalResponse{signedResponse("alice", "good")},
			mspErr:    errors.New("unknown to msp"),
			parties:   []string{"alice"},
			wantErr:   "signature of party [" + view.Identity("alice").String() + "] does not verify: unknown to msp",
		},
		{
			name:      "other endorser",
			responses: []driver.ProposalResponse{signedResponse("alice", "good")},
			parties:   []string{"bob"},
			wantErr:   "no proposal response from party [" + view.Identity("bob").String() + "]",
		},
		{
			name:      "response replayed from another transaction",
			responses: []driver.ProposalResponse{signedResponse("alice", "good"), replayed},
			parties:   []string{"alice", "bob"},
			wantErr:   "proposal response of party [" + view.Identity("bob").String() + "] endorses a different payload",
		},
		{
			name:      "no parties",
			responses: []driver.ProposalResponse{signedResponse("alice", "good")},
			wantErr:   "no parties to verify endorsements against",
		},
		{
			name:      "one party missing",
			responses: []driver.ProposalResponse{signedResponse("alice", "good"), signedResponse("bob", "bad")},
			parties:   []string{"alice", "bob"},
			wantErr:   "signature of party [" + view.Identity("bob").String() + "] does not verify: invalid signature",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeCM := &fdrivermock.ChannelMembership{}
			fakeCM.GetVerifierReturns(verifierAccepting("good"), tc.mspErr)
			fakeCH := &fdrivermock.Channel{}
			fakeCH.ChannelMembershipReturns(fakeCM)
			fakeFNS := &fdrivermock.FabricNetworkService{}
			fakeFNS.ChannelReturns(fakeCH, nil)
			fakeTx := &fdrivermock.Transaction{}
			fakeTx.ChannelReturns("ch1")
			fakeTx.ProposalResponsesReturns(tc.responses, nil)
			et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fakeFNS, "net1"), fakeTx)}
			if tc.txProvider {
				vp := &fdrivermock.ChannelMembership{}
				vp.GetVerifierReturns(verifierAccepting("good"), nil)
				et.AppendVerifierProvider(vp)
			}

			parties := make([]view.Identity, len(tc.parties))
			for i, p := range tc.parties {
				parties[i] = view.Identity(p)
			}
			err := et.HasBeenEndorsedBy(parties...)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}

	t.Run("no verifier provider", func(t *testing.T) {
		t.Parallel()
		responses := []*fabric.ProposalResponse{fabric.NewProposalResponse(signedResponse("alice", "good"))}
		require.ErrorContains(t, endorsedBy(nil, responses, nil, view.Identity("alice")), "no verifier provider")
	})

	t.Run("response for another transaction", func(t *testing.T) {
		t.Parallel()
		fakeCM := &fdrivermock.ChannelMembership{}
		fakeCM.GetVerifierReturns(verifierAccepting("good"), nil)
		fakeCh := &fdrivermock.Channel{}
		fakeCh.ChannelMembershipReturns(fakeCM)
		fakeFNS := &fdrivermock.FabricNetworkService{}
		fakeFNS.ChannelReturns(fakeCh, nil)
		fakeTx := &fdrivermock.Transaction{}
		fakeTx.ChannelReturns("ch1")
		wrongTxResp := &endorsingProposalResponse{
			ProposalResponse: signedResponse("alice", "good"),
			endorsesErr:      errors.New("proposal response does not endorse transaction [tx1]"),
		}
		fakeTx.ProposalResponsesReturns([]driver.ProposalResponse{signedResponse("bob", "good"), wrongTxResp}, nil)

		et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fakeFNS, "net1"), fakeTx)}
		require.ErrorContains(t, et.HasBeenEndorsedBy(view.Identity("alice")), "does not endorse transaction [tx1]")
	})

	t.Run("proposal responses error", func(t *testing.T) {
		t.Parallel()
		fakeTx := &fdrivermock.Transaction{}
		fakeTx.ProposalResponsesReturns(nil, errors.New("no responses"))
		et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, &fdrivermock.FabricNetworkService{}, "net1"), fakeTx)}
		require.ErrorContains(t, et.HasBeenEndorsedBy([]byte("alice")), "no responses")
	})

	t.Run("channel error", func(t *testing.T) {
		t.Parallel()
		fakeFNS := &fdrivermock.FabricNetworkService{}
		fakeFNS.ChannelReturns(nil, errors.New("no channel"))
		fakeTx := &fdrivermock.Transaction{}
		fakeTx.ChannelReturns("ch1")
		et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fakeFNS, "net1"), fakeTx)}
		require.ErrorContains(t, et.HasBeenEndorsedBy([]byte("alice")), "no channel")
	})
}

type endorsingProposalResponse struct {
	driver.ProposalResponse
	endorsesErr error
}

func (r *endorsingProposalResponse) Endorses(driver.Transaction) error { return r.endorsesErr }

func TestTransactionConstructors(t *testing.T) {
	t.Parallel()
	fakeSP := &vmock.ServiceProvider{}
	fakeFNSP := &fdrivermock.FabricNetworkServiceProvider{}
	fakeFNS := &fdrivermock.FabricNetworkService{}
	fakeFNS.NameReturns("net1")
	fakeFNSP.FabricNetworkServiceReturns(fakeFNS, nil)

	fakeNSP := fabric.NewNetworkServiceProvider(fakeFNSP, nil)

	networkServiceProviderType := reflect.TypeFor[*fabric.NetworkServiceProvider]()
	fakeSP.GetServiceCalls(func(v any) (any, error) {
		if v == networkServiceProviderType {
			return fakeNSP, nil
		}
		return nil, nil
	})

	fakeLM := &fdrivermock.LocalMembership{}
	fakeLM.DefaultIdentityReturns([]byte("alice"))
	fakeFNS.LocalMembershipReturns(fakeLM)
	fakeIP := &fdrivermock.IdentityProvider{}
	fakeFNS.IdentityProviderReturns(fakeIP)

	// Test NewTransaction
	fakeTM := &fdrivermock.TransactionManager{}
	fakeFNS.TransactionManagerReturns(fakeTM)
	fakeCH := &fdrivermock.Channel{}
	fakeCH.NameReturns("ch1")
	fakeFNS.ChannelReturns(fakeCH, nil)

	fakeTx := &fdrivermock.Transaction{}
	fakeTM.NewTransactionReturns(fakeTx, nil)

	tx, err := newWithOptions(context.Background(), fakeSP, nil, false, fabric.WithChannel("ch1"))
	require.NoError(t, err)
	require.NotNil(t, tx)

	// Test receivedTransactionFromBytes
	fakeTM.NewTransactionFromBytesReturns(fakeTx, nil)
	tx, err = receivedTransactionFromBytes(context.Background(), fakeSP, "", legacyRaw)
	require.NoError(t, err)
	require.NotNil(t, tx)

	// Test NewTransactionFromEnvelopeBytes
	fakeTM.NewTransactionFromEnvelopeBytesReturns(fakeTx, nil)
	tx, err = NewTransactionFromEnvelopeBytes(context.Background(), fakeSP, []byte("raw"))
	require.NoError(t, err)
	require.NotNil(t, tx)
}
