/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package transaction

import (
	"crypto/sha256"
	"encoding/json"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

type Envelope struct {
	e   *common.Envelope
	upe *UnpackedEnvelope
}

func NewEnvelope() *Envelope {
	return &Envelope{
		e: &common.Envelope{},
	}
}

func NewEnvelopeFromEnv(e *common.Envelope) (*Envelope, error) {
	upe, _, err := UnpackEnvelope(e)
	if err != nil {
		return nil, err
	}
	return &Envelope{
		e:   e,
		upe: upe,
	}, nil
}

func (e *Envelope) TxID() string {
	return e.upe.TxID
}

func (e *Envelope) Nonce() []byte {
	return e.upe.Nonce
}

func (e *Envelope) Creator() []byte {
	return e.upe.Creator
}

func (e *Envelope) Results() []byte {
	return e.upe.Results
}

func (e *Envelope) Bytes() ([]byte, error) {
	return proto.Marshal(e.e)
}

func (e *Envelope) FromBytes(raw []byte) error {
	if err := proto.Unmarshal(raw, e.e); err != nil {
		return err
	}
	upe, _, err := UnpackEnvelope(e.e)
	if err != nil {
		return err
	}
	e.upe = upe
	return nil
}

func (e *Envelope) Envelope() *common.Envelope {
	return e.e
}

func (e *Envelope) String() string {
	s, err := json.MarshalIndent(e.e, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(s)
}

// UnpackedEnvelope is an endorser transaction envelope read by UnpackEnvelopePayload.
// ChaincodeName, ChaincodeVersion, Input, Function and Args come from the
// transaction's invocation spec, which Fabric's committer does not read: for a VALID
// transaction they can be empty, and Input nil.
type UnpackedEnvelope struct {
	TxID              string
	Ch                string
	ChaincodeName     string
	ChaincodeVersion  string
	Input             *peer.ChaincodeInput
	Nonce             []byte
	Creator           []byte
	Results           []byte
	Function          string
	Args              []string
	ChannelHeader     *common.ChannelHeader
	SignatureHeader   *common.SignatureHeader
	ProposalResponses []*peer.ProposalResponse
	Envelope          []byte
	// ProposalHash is the hash of the proposal the envelope carries: its channel header,
	// signature header and chaincode proposal payload.
	ProposalHash []byte
	// EndorsedProposalHash is the proposal hash the endorsements sign.
	EndorsedProposalHash []byte
}

func UnpackEnvelopeFromBytes(raw []byte) (*UnpackedEnvelope, int32, error) {
	env := &common.Envelope{}
	if err := proto.Unmarshal(raw, env); err != nil {
		return nil, -1, err
	}
	return UnpackEnvelope(env)
}

func GetChannelHeaderType(raw []byte) (common.HeaderType, error) {
	env := &common.Envelope{}
	if err := proto.Unmarshal(raw, env); err != nil {
		return -1, err
	}
	payl, err := protoutil.UnmarshalPayload(env.Payload)
	if err != nil {
		return -1, errors.Wrap(err, "failed to unmarshal payload")
	}
	if payl.Header == nil {
		return -1, errors.New("payload header is nil")
	}

	chdr, err := protoutil.UnmarshalChannelHeader(payl.Header.ChannelHeader)
	if err != nil {
		return -1, errors.Wrap(err, "failed to unmarshal channel header")
	}

	return common.HeaderType(chdr.Type), nil
}

func UnpackEnvelope(env *common.Envelope) (*UnpackedEnvelope, int32, error) {
	return UnpackEnvelopePayload(env.Payload)
}

// UnpackEnvelopePayload unpacks the marshaled payload of an endorser transaction
// envelope and returns it with its header type. A malformed payload yields an error
// instead of a panic. It requires what Fabric's committer requires of an endorser
// transaction (a Transaction with an action, its ChaincodeActionPayload with an Action,
// the ProposalResponsePayload and its ChaincodeAction) and no more: the invocation spec
// is optional, see UnpackedEnvelope.
func UnpackEnvelopePayload(payloadRaw []byte) (*UnpackedEnvelope, int32, error) {
	payl, err := protoutil.UnmarshalPayload(payloadRaw)
	if err != nil {
		return nil, -1, errors.Wrap(err, "failed to unmarshal payload")
	}
	if payl.Header == nil {
		return nil, -1, errors.New("payload header is nil")
	}

	chdr, err := protoutil.UnmarshalChannelHeader(payl.Header.ChannelHeader)
	if err != nil {
		return nil, -1, errors.Wrap(err, "failed to unmarshal channel header")
	}

	// validate the payload type
	if common.HeaderType(chdr.Type) != common.HeaderType_ENDORSER_TRANSACTION {
		return nil, chdr.Type, errors.Errorf("only EndorserClient Transactions are supported, provided type %d", chdr.Type)
	}

	sdr, err := protoutil.UnmarshalSignatureHeader(payl.Header.SignatureHeader)
	if err != nil {
		return nil, chdr.Type, errors.Wrap(err, "failed to unmarshal signature header")
	}

	// ...and the transaction...
	tx, err := protoutil.UnmarshalTransaction(payl.Data)
	if err != nil {
		return nil, chdr.Type, errors.Wrap(err, "VSCC error: GetTransaction failed")
	}

	if len(tx.Actions) == 0 {
		return nil, chdr.Type, errors.New("VSCC error: transaction has no actions")
	}
	actionPayload, err := protoutil.UnmarshalChaincodeActionPayload(tx.Actions[0].Payload)
	if err != nil {
		return nil, chdr.Type, errors.Wrap(err, "VSCC error: GetChaincodeActionPayload failed")
	}
	spec := chaincodeSpec(actionPayload.ChaincodeProposalPayload)

	if actionPayload.Action == nil {
		return nil, chdr.Type, errors.New("VSCC error: chaincode action payload has no action")
	}
	pRespPayload, err := protoutil.UnmarshalProposalResponsePayload(actionPayload.Action.ProposalResponsePayload)
	if err != nil {
		return nil, chdr.Type, errors.Wrap(err, "failed to unmarshal proposal response payload")
	}
	if pRespPayload.Extension == nil {
		return nil, chdr.Type, errors.New("nil pRespPayload.Extension")
	}
	respPayload, err := protoutil.UnmarshalChaincodeAction(pRespPayload.Extension)
	if err != nil {
		return nil, chdr.Type, errors.Wrap(err, "failed to unmarshal chaincode action")
	}

	logger.Debugf("envelope info: "+
		"len(env.Payload) [%d] - "+
		"len(payl.Header.ChannelHeader) [%d] - "+
		"len(payl.Header.SignatureHeader) [%d] - "+
		"len(payl.Data) [%d] - "+
		"len(tx.Actions[0].Payload) [%d] - "+
		"len(actionPayload.ChaincodeProposalPayload) [%d] - "+
		"len(actionPayload.Action.ProposalResponsePayload) [%d] - "+
		"len(pRespPayload.Extension) [%d]",
		len(payloadRaw),
		len(payl.Header.ChannelHeader),
		len(payl.Header.SignatureHeader),
		len(payl.Data),
		len(tx.Actions[0].Payload),
		len(actionPayload.ChaincodeProposalPayload),
		len(actionPayload.Action.ProposalResponsePayload),
		len(pRespPayload.Extension),
	)

	var function string
	var args []string
	for i, arg := range spec.GetInput().GetArgs() {
		if i == 0 {
			function = string(arg)
			continue
		}
		args = append(args, string(arg))
	}

	propHash := sha256.New()
	propHash.Write(payl.Header.ChannelHeader)
	propHash.Write(payl.Header.SignatureHeader)
	propHash.Write(actionPayload.ChaincodeProposalPayload)

	var proposalResponses []*peer.ProposalResponse
	for _, endorsement := range actionPayload.Action.Endorsements {
		proposalResponses = append(proposalResponses,
			&peer.ProposalResponse{
				Payload:     actionPayload.Action.ProposalResponsePayload,
				Endorsement: endorsement,
			})
	}

	return &UnpackedEnvelope{
		TxID:              chdr.TxId,
		Ch:                chdr.ChannelId,
		ChaincodeName:     spec.GetChaincodeId().GetName(),
		ChaincodeVersion:  spec.GetChaincodeId().GetVersion(),
		Input:             spec.GetInput(),
		Nonce:             sdr.Nonce,
		Creator:           sdr.Creator,
		Results:           respPayload.Results,
		Function:          function,
		Args:              args,
		ChannelHeader:     chdr,
		SignatureHeader:   sdr,
		ProposalResponses: proposalResponses,

		ProposalHash:         propHash.Sum(nil),
		EndorsedProposalHash: pRespPayload.ProposalHash,
	}, chdr.Type, nil
}

func (u *UnpackedEnvelope) ID() string {
	return u.TxID
}

func (u *UnpackedEnvelope) Channel() string {
	return u.Ch
}

func (u *UnpackedEnvelope) FunctionAndParameters() (string, []string) {
	return u.Function, u.Args
}

// chaincodeSpec returns the ChaincodeSpec of the invocation spec in the marshaled
// ChaincodeProposalPayload cpp, or nil if cpp or its invocation spec does not parse
// or carries none. Fabric's committer only hashes cpp and never reads the invocation
// spec, so a VALID transaction may carry any of these shapes.
func chaincodeSpec(cpp []byte) *peer.ChaincodeSpec {
	payload, err := protoutil.UnmarshalChaincodeProposalPayload(cpp)
	if err != nil {
		return nil
	}
	cis, err := protoutil.UnmarshalChaincodeInvocationSpec(payload.Input)
	if err != nil {
		return nil
	}
	return cis.ChaincodeSpec
}
