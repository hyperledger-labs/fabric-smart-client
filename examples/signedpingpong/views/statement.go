/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import (
	"encoding/binary"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/common/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/view"
)

// The tags name the message a signature is for. A signature made for one tag does not verify
// for the other, so bob cannot pass alice's ping off as a pong, and no other protocol that signs
// with the same key can have its signatures taken for either.
const (
	pingTag = "fsc/examples/signedpingpong/v1/ping"
	pongTag = "fsc/examples/signedpingpong/v1/pong"
)

// statement is what a party signs: text, said by the node with PKID signer to the node with
// PKID verifier, in the session sessionID, as the message tag names. Only the text and the
// signature travel; the receiver rebuilds the rest from its own session, never from the message.
type statement struct {
	tag       string
	sessionID string
	signer    []byte
	verifier  []byte
	text      string
}

// outgoing is the statement this node signs for text on the session described by info.
func outgoing(tag string, info view.SessionInfo, text string) statement {
	return statement{tag: tag, sessionID: info.ID, signer: info.LocalPKID, verifier: info.RemotePKID, text: text}
}

// incoming is the statement this node verifies for text received on the session described by
// info. It is the other end's outgoing statement, since one end's LocalPKID is the other's
// RemotePKID.
func incoming(tag string, info view.SessionInfo, text string) statement {
	return statement{tag: tag, sessionID: info.ID, signer: info.RemotePKID, verifier: info.LocalPKID, text: text}
}

// bytes returns the bytes a signature covers: 0x00, then tag, session ID, signer PKID, verifier
// PKID and text, each after its length as a uvarint. The lengths keep the fields apart, so
// ("ab", "c") and ("a", "bc") give different bytes. The leading 0x00 keeps the bytes from
// reading as a protobuf message, the format of most other things a key may sign.
func (s statement) bytes() []byte {
	out := []byte{0x00}
	for _, field := range [][]byte{[]byte(s.tag), []byte(s.sessionID), s.signer, s.verifier, []byte(s.text)} {
		out = binary.AppendUvarint(out, uint64(len(field)))
		out = append(out, field...)
	}
	return out
}

// refusesReplay returns an error if sig, a valid signature over s, also verifies for s under
// otherTag or in another session. It is a check for the demo's spec: an application verifies
// once, with the statement it expects.
func refusesReplay(v driver.Verifier, s statement, otherTag string, sig []byte) error {
	otherMessage, otherSession := s, s
	otherMessage.tag = otherTag
	otherSession.sessionID += "x"
	if v.Verify(otherMessage.bytes(), sig) == nil {
		return errors.Errorf("signature for %s also verifies for %s", s.tag, otherTag)
	}
	if v.Verify(otherSession.bytes(), sig) == nil {
		return errors.New("signature also verifies for another session")
	}
	return nil
}
