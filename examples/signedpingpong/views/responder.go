/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	commsession "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/session"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/utils"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/endpoint"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/sig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// BobResponder receives alice's signed ping, verifies it, and replies with his own signed pong.
type BobResponder struct{}

func (*BobResponder) Call(viewCtx view.Context) (any, error) {
	sigSvc, err := sig.GetService(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed getting sig service")
	}
	endpointSvc := endpoint.GetService(viewCtx)

	// Receive alice's signed ping.
	session, payload, err := commsession.ReadFirstMessage(viewCtx)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed reading alice's message")
	}
	msg, err := utils.UnmarshalSignedMessage(payload)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed unmarshalling alice's message")
	}
	info := session.Info()

	// Resolve alice's identity from the session's RemotePKID and verify the statement rebuilt
	// from this session, before reading the text.
	aliceID, err := endpointSvc.GetIdentity("", info.RemotePKID)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed resolving alice's identity")
	}
	verifier, err := sigSvc.GetVerifier(aliceID)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed getting verifier for alice")
	}
	ping := incoming(pingTag, info, string(msg.Payload))
	if err := verifier.Verify(ping.bytes(), msg.Signature); err != nil {
		return nil, errors.Wrap(err, "bob: alice's signature verification failed")
	}
	// A check for the demo's spec: the signature is good for this ping only.
	if err := refusesReplay(verifier, ping, pongTag, msg.Signature); err != nil {
		return nil, errors.Wrap(err, "bob")
	}
	if ping.text != aliceMsg {
		return nil, errors.Errorf("bob: expected %q, got %q", aliceMsg, ping.text)
	}

	// Sign the pong with the local identity from the session and send it.
	localID, err := endpointSvc.GetIdentity("", info.LocalPKID)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed resolving local identity")
	}
	signer, err := sigSvc.GetSigner(localID)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed getting signer")
	}
	signature, err := signer.Sign(outgoing(pongTag, info, bobMsg).bytes())
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed signing")
	}
	raw, err := utils.MarshalSignedMessage([]byte(bobMsg), signature)
	if err != nil {
		return nil, errors.Wrap(err, "bob: failed marshalling reply")
	}
	if err := session.Send(viewCtx.Context(), raw); err != nil {
		return nil, errors.Wrap(err, "bob: failed sending reply")
	}

	return "OK", nil
}
