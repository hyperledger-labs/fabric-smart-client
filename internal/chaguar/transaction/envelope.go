/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"encoding/json"

	"github.com/Chaguar/common/protoutil"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type Envelope struct {
	protoEnvelope *cb.Envelope
	txID          string
}

func NewEmptyEnvelope() *Envelope {
	return &Envelope{
		protoEnvelope: &cb.Envelope{},
	}
}

func NewEnvelope(txID string, protoEnvelope *cb.Envelope) *Envelope {
	return &Envelope{
		protoEnvelope: protoEnvelope,
		txID:          txID,
	}
}

func (e *Envelope) TxID() string {
	return e.txID
}

func (e *Envelope) Bytes() ([]byte, error) {
	return protoutil.Marshal(e.protoEnvelope)
}

// FromBytes sets the envelope to the serialized envelope raw, and its txID to the
// one in the envelope's channel header. It fails if raw or its payload or channel
// header does not unmarshal, and then leaves the envelope unchanged.
func (e *Envelope) FromBytes(raw []byte) error {
	env, err := protoutil.UnmarshalEnvelope(raw)
	if err != nil {
		return err
	}
	payl, err := protoutil.UnmarshalPayload(env.Payload)
	if err != nil {
		return errors.Wrap(err, "failed to unmarshal payload")
	}
	chdr, err := protoutil.UnmarshalChannelHeader(payl.GetHeader().GetChannelHeader())
	if err != nil {
		return errors.Wrap(err, "failed to unmarshal channel header")
	}
	e.protoEnvelope, e.txID = env, chdr.TxId
	return nil
}

func (e *Envelope) String() string {
	s, err := json.MarshalIndent(e.protoEnvelope, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(s)
}

func (e *Envelope) Envelope() *cb.Envelope {
	return e.protoEnvelope
}

type UnpackedEnvelope struct {
	TxID     string
	Results  []byte
	Envelope []byte
}

func UnpackEnvelopeFromBytes(raw []byte) (*UnpackedEnvelope, int32, error) {
	env := &cb.Envelope{}
	if err := proto.Unmarshal(raw, env); err != nil {
		return nil, -1, err
	}
	return UnpackEnvelope(env)
}

func UnpackEnvelope(env *cb.Envelope) (*UnpackedEnvelope, int32, error) {
	return UnpackEnvelopePayload(env.Payload)
}

func UnpackEnvelopePayload(payloadRaw []byte) (*UnpackedEnvelope, int32, error) {
	payl, err := protoutil.UnmarshalPayload(payloadRaw)
	if err != nil {
		return nil, -1, errors.Wrap(err, "failed to unmarshal payload")
	}

	chdr, err := protoutil.UnmarshalChannelHeader(payl.GetHeader().GetChannelHeader())
	if err != nil {
		return nil, -1, errors.Wrap(err, "failed to unmarshal channel header")
	}

	// validate the payload type
	if cb.HeaderType(chdr.Type) != cb.HeaderType_MESSAGE {
		return nil, chdr.Type, errors.Errorf("only HeaderType_MESSAGE Transactions are supported, provided type %d", chdr.Type)
	}

	return &UnpackedEnvelope{
		TxID:    chdr.TxId,
		Results: payl.Data,
	}, chdr.Type, nil
}

func (u *UnpackedEnvelope) ID() string {
	return u.TxID
}
