/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package server

import (
	"crypto/sha256"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/viewservicepb"
)

// UnmarshalCommand unmarshals a Command message.
func UnmarshalCommand(raw []byte) (*viewservicepb.Command, error) {
	command := &viewservicepb.Command{}
	err := proto.Unmarshal(raw, command)
	if err != nil {
		return nil, err
	}

	return command, nil
}

type TimeFunc func() time.Time

// SignerProvider models the signer provider for the view service.
type SignerProvider interface {
	GetSigner(identity view.Identity) (view.Signer, error)
}

// ResponseMarshaler produces SignedCommandResponse.
type ResponseMarshaler struct {
	identityProvider IdentityProvider
	sigService       SignerProvider
	time             TimeFunc
}

// NewResponseMarshaler returns a new instance of the response marshaler.
func NewResponseMarshaler(identityProvider IdentityProvider, sigService SignerProvider) (*ResponseMarshaler, error) {
	return &ResponseMarshaler{
		identityProvider: identityProvider,
		sigService:       sigService,
		time:             time.Now,
	}, nil
}

// MarshalCommandResponse marshals and signs the given response payload.
func (s *ResponseMarshaler) MarshalCommandResponse(command []byte, responsePayload any) (*viewservicepb.SignedCommandResponse, error) {
	cr, err := commandResponseFromPayload(responsePayload)
	if err != nil {
		return nil, err
	}

	ts := timestamppb.New(s.time())
	if err := ts.CheckValid(); err != nil {
		return nil, err
	}

	did := s.identityProvider.DefaultIdentity()
	cr.Header = &viewservicepb.CommandResponseHeader{
		Creator:     did,
		CommandHash: s.computeHash(command),
		Timestamp:   ts,
	}

	return s.createSignedCommandResponse(cr)
}

func (s *ResponseMarshaler) createSignedCommandResponse(cr *viewservicepb.CommandResponse) (*viewservicepb.SignedCommandResponse, error) {
	raw, err := proto.Marshal(cr)
	if err != nil {
		return nil, err
	}

	did := s.identityProvider.DefaultIdentity()
	dSigner, err := s.sigService.GetSigner(did)
	if err != nil {
		return nil, err
	}
	signature, err := dSigner.Sign(raw)
	if err != nil {
		return nil, err
	}

	return &viewservicepb.SignedCommandResponse{
		Response:  raw,
		Signature: signature,
	}, nil
}

// computeHash returns the CommandHash a response carries: the SHA-256 of the
// command it answers. decodeResponse in
// platform/view/services/viewservice/client checks it with the same SHA-256, so
// the hash is part of the client/server protocol.
func (*ResponseMarshaler) computeHash(data []byte) (hash []byte) {
	h := sha256.Sum256(data)
	return h[:]
}

func commandResponseFromPayload(payload any) (*viewservicepb.CommandResponse, error) {
	switch t := payload.(type) {
	case *viewservicepb.CommandResponse_Err:
		return &viewservicepb.CommandResponse{Payload: t}, nil
	case *viewservicepb.CommandResponse_CallViewResponse:
		return &viewservicepb.CommandResponse{Payload: t}, nil
	default:
		return nil, errors.Errorf("command type not recognized: %T", t)
	}
}
