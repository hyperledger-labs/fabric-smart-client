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

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/endorser/mock"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/binding_store.go -fake-name BindingStore github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver.BindingStore
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/channel.go -fake-name Channel github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Channel
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/channel_membership.go -fake-name ChannelMembership github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.ChannelMembership
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/config_service.go -fake-name ConfigService github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.ConfigService
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/context.go -fake-name Context github.com/hyperledger-labs/fabric-smart-client/platform/view.Context
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/envelope.go -fake-name Envelope github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Envelope
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/finality.go -fake-name Finality github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Finality
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/fns.go -fake-name FabricNetworkService github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.FabricNetworkService
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/fns_provider.go -fake-name FabricNetworkServiceProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.FabricNetworkServiceProvider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/identity_provider.go -fake-name IdentityProvider github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.IdentityProvider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/local_membership.go -fake-name LocalMembership github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.LocalMembership
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/ordering.go -fake-name Ordering github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Ordering
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/proposal.go -fake-name Proposal github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Proposal
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/proposal_response.go -fake-name ProposalResponse github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.ProposalResponse
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/provider.go -fake-name Provider github.com/hyperledger-labs/fabric-smart-client/platform/view/driver.Provider
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/rwset.go -fake-name RWSet github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.RWSet
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/session.go -fake-name Session github.com/hyperledger-labs/fabric-smart-client/platform/view.Session
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/signed_proposal.go -fake-name SignedProposal github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.SignedProposal
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/transaction.go -fake-name Transaction github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Transaction
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/transaction_manager.go -fake-name TransactionManager github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.TransactionManager
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/transaction_service.go -fake-name EndorserTransactionService github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.EndorserTransactionService
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/vault.go -fake-name Vault github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver.Vault
//go:generate counterfeiter -header ../../../../scripts/mock-header.txt -o mock/verifier.go -fake-name Verifier github.com/hyperledger-labs/fabric-smart-client/platform/view/driver.Verifier

func TestTransaction(t *testing.T) {
	t.Parallel()
	fakeFNS := &mock.FabricNetworkService{}
	fakeFNS.NameReturns("net1")
	fakeTx := &mock.Transaction{}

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

	et.SetProposal("cc1", "v1", "func", "p1")
	require.Equal(t, 1, fakeTx.SetProposalCallCount())

	// Test RWSet
	fakeRWS := &mock.RWSet{}
	fakeTx.GetRWSetReturns(fakeRWS, nil)
	rws, err := et.RWSet(t.Context())
	require.NoError(t, err)
	require.NotNil(t, rws)

	fakeRWS.BytesReturns([]byte("results"), nil)
	res, _ := et.Results(t.Context())
	require.Equal(t, []byte("results"), res)

	// Hash uses Bytes()
	fakeTx.BytesReturns([]byte("bytes"), nil)
	h, _ := et.Hash()
	require.NotNil(t, h)

	// Test Bytes
	fakeTx.BytesReturns([]byte("bytes"), nil)
	b, _ := et.Bytes()
	require.Equal(t, []byte("bytes"), b)

	fakeTx.BytesNoTransientReturns([]byte("bytes-nt"), nil)
	bnt, _ := et.BytesNoTransient()
	require.Equal(t, []byte("bytes-nt"), bnt)

	fakeTx.RawReturns([]byte("raw"), nil)
	raw, _ := et.Raw()
	require.Equal(t, []byte("raw"), raw)

	// Test Creator
	fakeTx.CreatorReturns([]byte("creator"))
	require.Equal(t, []byte("creator"), []byte(et.Creator()))

	// Test Endorsements
	fakeTx.EndorseReturns(nil)
	require.NoError(t, et.Endorse(t.Context()))

	fakeTx.EndorseWithIdentityReturns(nil)
	require.NoError(t, et.EndorseWithIdentity(t.Context(), []byte("id1")))

	fakeTx.EndorseWithSignerReturns(nil)
	require.NoError(t, et.EndorseWithSigner(t.Context(), []byte("id1"), nil))

	fakeTx.EndorseProposalReturns(nil)
	require.NoError(t, et.EndorseProposal(t.Context()))

	fakeTx.EndorseProposalWithIdentityReturns(nil)
	require.NoError(t, et.EndorseProposalWithIdentity(t.Context(), []byte("id1")))

	fakeTx.EndorseProposalResponseReturns(nil)
	require.NoError(t, et.EndorseProposalResponse(t.Context()))

	fakeTx.EndorseProposalResponseWithIdentityReturns(nil)
	require.NoError(t, et.EndorseProposalResponseWithIdentity(t.Context(), []byte("id1")))

	// Test Proposal Responses
	fakeTx.ProposalResponseReturns([]byte("pr"), nil)
	pr, _ := et.ProposalResponse()
	require.Equal(t, []byte("pr"), pr)

	fakePR := &mock.ProposalResponse{}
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

	// Test Hash error
	fakeTx.BytesReturns(nil, fmt.Errorf("err"))
	_, err = et.Hash()
	require.Error(t, err)
	fakeTx.BytesReturns([]byte("bytes"), nil)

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
func signedResponse(endorser, sig string) *mock.ProposalResponse {
	pr := &mock.ProposalResponse{}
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
func verifierAccepting(good string) *mock.Verifier {
	v := &mock.Verifier{}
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
			fakeCM := &mock.ChannelMembership{}
			fakeCM.GetVerifierReturns(verifierAccepting("good"), tc.mspErr)
			fakeCH := &mock.Channel{}
			fakeCH.ChannelMembershipReturns(fakeCM)
			fakeFNS := &mock.FabricNetworkService{}
			fakeFNS.ChannelReturns(fakeCH, nil)
			fakeTx := &mock.Transaction{}
			fakeTx.ChannelReturns("ch1")
			fakeTx.ProposalResponsesReturns(tc.responses, nil)
			et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fakeFNS, "net1"), fakeTx)}
			if tc.txProvider {
				vp := &mock.ChannelMembership{}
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
		require.ErrorContains(t, endorsedBy(responses, nil, view.Identity("alice")), "no verifier provider")
	})

	t.Run("proposal responses error", func(t *testing.T) {
		t.Parallel()
		fakeTx := &mock.Transaction{}
		fakeTx.ProposalResponsesReturns(nil, errors.New("no responses"))
		et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, &mock.FabricNetworkService{}, "net1"), fakeTx)}
		require.ErrorContains(t, et.HasBeenEndorsedBy([]byte("alice")), "no responses")
	})

	t.Run("channel error", func(t *testing.T) {
		t.Parallel()
		fakeFNS := &mock.FabricNetworkService{}
		fakeFNS.ChannelReturns(nil, errors.New("no channel"))
		fakeTx := &mock.Transaction{}
		fakeTx.ChannelReturns("ch1")
		et := &Transaction{Transaction: fabric.NewTransaction(fabric.NewNetworkService(nil, fakeFNS, "net1"), fakeTx)}
		require.ErrorContains(t, et.HasBeenEndorsedBy([]byte("alice")), "no channel")
	})
}

func TestTransactionConstructors(t *testing.T) {
	t.Parallel()
	fakeSP := &mock.Provider{}
	fakeFNSP := &mock.FabricNetworkServiceProvider{}
	fakeFNS := &mock.FabricNetworkService{}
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

	fakeLM := &mock.LocalMembership{}
	fakeLM.DefaultIdentityReturns([]byte("alice"))
	fakeFNS.LocalMembershipReturns(fakeLM)
	fakeIP := &mock.IdentityProvider{}
	fakeFNS.IdentityProviderReturns(fakeIP)

	// Test NewTransaction
	fakeTM := &mock.TransactionManager{}
	fakeFNS.TransactionManagerReturns(fakeTM)
	fakeCH := &mock.Channel{}
	fakeCH.NameReturns("ch1")
	fakeFNS.ChannelReturns(fakeCH, nil)

	fakeTx := &mock.Transaction{}
	fakeTM.NewTransactionReturns(fakeTx, nil)

	tx, err := newWithOptions(context.Background(), fakeSP, fabric.WithChannel("ch1"))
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
