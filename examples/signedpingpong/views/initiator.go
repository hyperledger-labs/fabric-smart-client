/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package views holds the two views of the signed ping pong demo: alice's initiator and bob's
// responder. Each signs a statement bound to its session with the identity of the session's
// LocalPKID, and verifies the other's with the identity of its RemotePKID.
package views

import (
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	commsession "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/utils"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

const (
	aliceMsg = "hello bob, signed by alice"
	bobMsg   = "hello alice, signed by bob"
)

// AliceInitiator opens a session to bob, sends a signed ping, and verifies bob's signed pong
// using the endpoint and sig services.
type AliceInitiator struct{}

func (*AliceInitiator) Call(viewCtx view.Context) (any, error) {
	identityProvider, err := id.GetProvider(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting identity provider")
	}
	bob := identityProvider.Identity("bob")

	session, err := viewCtx.GetSession(viewCtx.Initiator(), bob)
	if err != nil {
		return nil, errors.Wrap(err, "failed opening session to bob")
	}
	info := session.Info()

	sigSvc, err := sig.GetService(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "failed getting sig service")
	}
	endpointSvc := endpoint.GetService(viewCtx)

	// Resolve own identity from the session's LocalPKID and sign the ping.
	localID, err := endpointSvc.GetIdentity("", info.LocalPKID)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed resolving local identity")
	}
	signer, err := sigSvc.GetSigner(localID)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed getting signer")
	}
	signature, err := signer.Sign(outgoing(pingTag, info, aliceMsg).bytes())
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed signing")
	}

	raw, err := utils.MarshalSignedMessage([]byte(aliceMsg), signature)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed marshalling signed message")
	}
	if err := session.Send(viewCtx.Context(), raw); err != nil {
		return nil, errors.Wrap(err, "alice: failed sending")
	}

	// Wait for bob's signed pong.
	payload, err := commsession.ReadMessageWithContext(viewCtx.Context(), session, time.Minute)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed reading bob's reply")
	}
	msgOut, err := utils.UnmarshalSignedMessage(payload)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed unmarshalling reply")
	}

	// Resolve bob's identity from the session's RemotePKID and verify the statement rebuilt
	// from this session, before reading the text.
	bobID, err := endpointSvc.GetIdentity("", info.RemotePKID)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed resolving bob's identity")
	}
	verifier, err := sigSvc.GetVerifier(bobID)
	if err != nil {
		return nil, errors.Wrap(err, "alice: failed getting verifier for bob")
	}
	pong := incoming(pongTag, info, string(msgOut.Payload))
	if err := verifier.Verify(pong.bytes(), msgOut.Signature); err != nil {
		return nil, errors.Wrap(err, "alice: bob's signature verification failed")
	}
	// A check for the demo's spec: the signature is good for this pong only.
	if err := refusesReplay(verifier, pong, pingTag, msgOut.Signature); err != nil {
		return nil, errors.Wrap(err, "alice")
	}
	if pong.text != bobMsg {
		return nil, errors.Errorf("alice: expected %q, got %q", bobMsg, pong.text)
	}

	return "OK", nil
}
