/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package views

import "encoding/json"

// signedMessage is the wire format of a payload signed with the secret key of the sender's
// comm key pair. The sender's identity is not part of it: the receiver learns who the
// counterparty is from the transport-authenticated SessionInfo.RemotePKID, which it resolves
// to a full identity through the endpoint service.
type signedMessage struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

func marshalSignedMessage(payload, signature []byte) ([]byte, error) {
	return json.Marshal(&signedMessage{Payload: payload, Signature: signature})
}

func unmarshalSignedMessage(raw []byte) (*signedMessage, error) {
	msg := &signedMessage{}
	if err := json.Unmarshal(raw, msg); err != nil {
		return nil, err
	}
	return msg, nil
}
