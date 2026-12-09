/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/utils/proto"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// UnpackedEnvelope is an endorser transaction envelope read by
// UnpackEnvelopeFromPayloadAndCHHeader.
// ChaincodeName, ChaincodeVersion, Input, Function and Args come from the
// transaction's invocation spec, which Fabric's committer does not read: for a VALID
// transaction they can be empty, and Input nil.
//
// TODO: remove this and merge with that in transaction
type UnpackedEnvelope struct {
	NetworkID         string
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
}

func UnpackEnvelopeFromBytes(networkID string, raw []byte) (*UnpackedEnvelope, error) {
	env := &common.Envelope{}
	if err := proto.Unmarshal(raw, env); err != nil {
		return nil, err
	}
	return UnpackEnvelope(networkID, env)
}

// UnpackEnvelope unmarshals env.Payload and its channel header, rejecting a payload
// with a nil Header, then delegates to UnpackEnvelopeFromPayloadAndCHHeader.
func UnpackEnvelope(networkID string, env *common.Envelope) (*UnpackedEnvelope, error) {
	payl, err := protoutil.UnmarshalPayload(env.Payload)
	if err != nil {
		return nil, errors.Wrap(err, "VSCC error: GetPayload failed")
	}
	if payl.Header == nil {
		return nil, errors.New("payload header is nil")
	}

	chdr, err := protoutil.UnmarshalChannelHeader(payl.Header.ChannelHeader)
	if err != nil {
		return nil, err
	}

	return UnpackEnvelopeFromPayloadAndCHHeader(networkID, payl, chdr)
}

// UnpackEnvelopeFromPayloadAndCHHeader extracts an UnpackedEnvelope from an already
// unmarshaled payload and channel header. payl and chdr may come from an untrusted
// source (a peer-supplied block or envelope), so every nested field it reads is checked
// before use and a malformed value yields an error instead of a panic. It requires what
// Fabric's committer requires of an endorser transaction (a Transaction with an action,
// its ChaincodeActionPayload with an Action, the ProposalResponsePayload and its
// ChaincodeAction) and no more: the invocation spec is optional, see UnpackedEnvelope.
func UnpackEnvelopeFromPayloadAndCHHeader(networkID string, payl *common.Payload, chdr *common.ChannelHeader) (*UnpackedEnvelope, error) {
	// validate the payload type
	if common.HeaderType(chdr.Type) != common.HeaderType_ENDORSER_TRANSACTION {
		return nil, errors.Errorf("only EndorserClient Transactions are supported, provided type %d", chdr.Type)
	}

	sdr, err := protoutil.UnmarshalSignatureHeader(payl.Header.SignatureHeader)
	if err != nil {
		return nil, err
	}

	// ...and the transaction...
	tx, err := protoutil.UnmarshalTransaction(payl.Data)
	if err != nil {
		return nil, errors.Wrap(err, "VSCC error: GetTransaction failed")
	}
	if len(tx.Actions) == 0 {
		return nil, errors.New("VSCC error: transaction has no actions")
	}

	actionPayload, err := protoutil.UnmarshalChaincodeActionPayload(tx.Actions[0].Payload)
	if err != nil {
		return nil, errors.Wrap(err, "VSCC error: GetChaincodeActionPayload failed")
	}
	spec := chaincodeSpec(actionPayload.ChaincodeProposalPayload)

	if actionPayload.Action == nil {
		return nil, errors.New("VSCC error: chaincode action payload has no action")
	}
	pRespPayload, err := protoutil.UnmarshalProposalResponsePayload(actionPayload.Action.ProposalResponsePayload)
	if err != nil {
		err = errors.Errorf("GetProposalResponsePayload error %s", err)
		return nil, err
	}
	if pRespPayload.Extension == nil {
		err = errors.New("nil pRespPayload.Extension")
		return nil, err
	}
	respPayload, err := protoutil.UnmarshalChaincodeAction(pRespPayload.Extension)
	if err != nil {
		err = errors.Errorf("GetChaincodeAction error %s", err)
		return nil, err
	}

	var function string
	var args []string
	for i, arg := range spec.GetInput().GetArgs() {
		if i == 0 {
			function = string(arg)
			continue
		}
		args = append(args, string(arg))
	}

	var proposalResponses []*peer.ProposalResponse
	for _, endorsement := range actionPayload.Action.Endorsements {
		proposalResponses = append(proposalResponses,
			&peer.ProposalResponse{
				Payload:     actionPayload.Action.ProposalResponsePayload,
				Endorsement: endorsement,
			})
	}

	return &UnpackedEnvelope{
		NetworkID:         networkID,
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
	}, nil
}

func (u *UnpackedEnvelope) ID() string {
	return u.TxID
}

func (u *UnpackedEnvelope) Network() string {
	return u.NetworkID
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
