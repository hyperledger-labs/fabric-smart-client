/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaincode

import (
	"encoding/base64"
	"testing"

	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/stretchr/testify/require"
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
