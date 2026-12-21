/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"context"
	"encoding/base64"
	"testing"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/peerclient"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// TestCheckQueryResponses checks every response is required to be endorsed
// and to agree with the first, and that the error names the response by index
// without its payload, which is the query result. An unendorsed response keeps
// the peer's message: Panurus detects an unknown transaction by it.
func TestCheckQueryResponses(t *testing.T) {
	t.Parallel()

	secret := []byte("secret-result")
	ok := func() *pb.ProposalResponse {
		return &pb.ProposalResponse{
			Endorsement: &pb.Endorsement{},
			Response:    &pb.Response{Status: 200, Message: "OK", Payload: secret},
		}
	}
	noEndorsement, noResponse := ok(), ok()
	noEndorsement.Endorsement = nil
	noEndorsement.Response.Status, noEndorsement.Response.Message = 500, "no such transaction ID [tx1]"
	noResponse.Response = nil
	otherPayload, otherStatus, otherMessage := ok(), ok(), ok()
	otherPayload.Response.Payload = []byte("other-result")
	otherStatus.Response.Status = 500
	otherMessage.Response.Message = "other"

	require.NoError(t, checkQueryResponses([]*pb.ProposalResponse{ok(), ok()}))

	tests := map[string]struct {
		responses []*pb.ProposalResponse
		want      string
	}{
		"none":                  {nil, "endorsement failure during query: no responses"},
		"first nil":             {[]*pb.ProposalResponse{nil}, "endorsement failure during query: response [0] is nil"},
		"later nil":             {[]*pb.ProposalResponse{ok(), nil}, "endorsement failure during query: response [1] is nil"},
		"first not endorsed":    {[]*pb.ProposalResponse{noEndorsement}, "endorsement failure during query: response [0] has no endorsement: status [500], message [no such transaction ID [tx1]]"},
		"later not endorsed":    {[]*pb.ProposalResponse{ok(), noEndorsement}, "endorsement failure during query: response [1] has no endorsement: status [500], message [no such transaction ID [tx1]]"},
		"later without payload": {[]*pb.ProposalResponse{ok(), noResponse}, "endorsement failure during query: response [1] has no response"},
		"payload differs":       {[]*pb.ProposalResponse{ok(), otherPayload}, "endorsement failure during query: response [1] payload does not match response [0]"},
		"status differs":        {[]*pb.ProposalResponse{ok(), otherStatus}, "endorsement failure during query: response [1] status does not match response [0]"},
		"message differs":       {[]*pb.ProposalResponse{ok(), otherMessage}, "endorsement failure during query: response [1] message does not match response [0]"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := checkQueryResponses(tc.responses)
			require.EqualError(t, err, tc.want)
			require.NotContains(t, err.Error(), string(secret))
			require.NotContains(t, err.Error(), base64.StdEncoding.EncodeToString(secret))
		})
	}
}

// fakePeer answers a proposal with its address as payload, or fails with err.
type fakePeer struct {
	peerclient.PeerClient
	address string
	err     error
}

func (p *fakePeer) EndorserClient(context.Context) (pb.EndorserClient, error) { return p, nil }
func (p *fakePeer) Address() string                                           { return p.address }
func (p *fakePeer) ProcessProposal(context.Context, *pb.SignedProposal, ...grpc.CallOption) (*pb.ProposalResponse, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &pb.ProposalResponse{Response: &pb.Response{Payload: []byte(p.address)}}, nil
}

// TestCollectResponses checks that a peer without a response is skipped only when
// skipping is on and a peer of the same MSP answered, and that the responses keep
// the order of the endorsers.
func TestCollectResponses(t *testing.T) {
	t.Parallel()

	down := errors.New("peer down")
	up := func(addr, msp string) endorser { return endorser{client: &fakePeer{address: addr}, mspID: msp} }
	fails := func(addr, msp string) endorser {
		return endorser{client: &fakePeer{address: addr, err: down}, mspID: msp}
	}

	tests := map[string]struct {
		endorsers []endorser
		skip      bool
		want      []string // payloads, nil when the call fails
	}{
		"all answer":                   {[]endorser{up("a1", "A"), up("b1", "B")}, true, []string{"a1", "b1"}},
		"skip peer of answered MSP":    {[]endorser{fails("a1", "A"), up("a2", "A"), up("b1", "B")}, true, []string{"a2", "b1"}},
		"fail when an MSP is silent":   {[]endorser{up("a1", "A"), fails("b1", "B")}, true, nil},
		"fail when no peer answers":    {[]endorser{fails("a1", "A"), fails("a2", "A")}, true, nil},
		"fail without skipping":        {[]endorser{fails("a1", "A"), up("a2", "A")}, false, nil},
		"skip in the connection group": {[]endorser{up("c1", ""), fails("c2", "")}, true, []string{"c1"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			responses, err := collectResponses(t.Context(), tc.endorsers, &pb.SignedProposal{}, tc.skip)
			if tc.want == nil {
				require.ErrorIs(t, err, down)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, r := range responses {
				got = append(got, string(r.Response.Payload))
			}
			require.Equal(t, tc.want, got)
		})
	}
}
