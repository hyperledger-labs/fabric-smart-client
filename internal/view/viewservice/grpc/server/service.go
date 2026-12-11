/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"context"
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// A Marshaller is responsible for marshaling and signing command responses.
type Marshaller interface {
	// MarshalCommandResponse marshals and signs the given response payload.
	MarshalCommandResponse(command []byte, responsePayload any) (*viewservicepb.SignedCommandResponse, error)
}

type Processor func(ctx context.Context, command *viewservicepb.Command) (any, error)

type Streamer func(sc *viewservicepb.SignedCommand, command *viewservicepb.Command, commandServer viewservicepb.ViewService_StreamCommandServer, marshaler Marshaller) error

// Service models the view service server.
type Service interface {
	viewservicepb.ViewServiceServer

	// RegisterProcessor registers a processor for the given command payload type.
	RegisterProcessor(typ reflect.Type, p Processor)
	// RegisterStreamer registers a streamer for the given command payload type.
	RegisterStreamer(typ reflect.Type, streamer Streamer)
}
