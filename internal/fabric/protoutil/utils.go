/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package protoutil

import (
	"bytes"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type SerializableSigner interface {
	Sign(message []byte) ([]byte, error)

	Serialize() ([]byte, error)
}

func UnmarshalTx(tx []byte) (*cb.Envelope, *cb.Payload, *cb.ChannelHeader, error) {
	env, err := UnmarshalEnvelope(tx)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "Error getting tx from block")
	}
	payl, err := UnmarshalPayload(env.Payload)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "unmarshal payload failed")
	}
	if payl.Header == nil {
		return nil, nil, nil, errors.New("envelope must have a Header")
	}
	chdr, err := UnmarshalChannelHeader(payl.Header.ChannelHeader)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "unmarshal channel header failed")
	}
	return env, payl, chdr, nil
}

// CreateEndorserSignedTX assembles an Envelope message from proposal, endorsements,
// and a signer. This function should be called by a client when it has
// collected enough endorsements for a proposal to create a transaction and
// submit it to peers for ordering
func CreateEndorserSignedTX(signer SerializableSigner, proposal driver.Proposal, resps ...driver.ProposalResponse) (*cb.Envelope, error) {
	hdr, data, err := CreateEndorserTX(signer, proposal, resps...)
	if err != nil {
		return nil, err
	}
	return CreateEnvelope(signer, hdr, data)
}

// CreateEndorserTX creates header and payload for an endorser transaction.
// It fails if a response is not successful or the responses' payloads differ;
// that error describes the payloads by length and hash only.
func CreateEndorserTX(signer SerializableSigner, proposal driver.Proposal, resps ...driver.ProposalResponse) (*cb.Header, []byte, error) {
	if len(resps) == 0 {
		return nil, nil, errors.New("at least one proposal response is required")
	}

	// the original header
	hdr, err := UnmarshalHeader(proposal.Header())
	if err != nil {
		return nil, nil, err
	}

	// the original payload
	pPayl, err := UnmarshalChaincodeProposalPayload(proposal.Payload())
	if err != nil {
		return nil, nil, err
	}

	// check that the signer is the same that is referenced in the header
	// TODO: maybe worth removing?
	signerBytes, err := signer.Serialize()
	if err != nil {
		return nil, nil, err
	}

	shdr, err := UnmarshalSignatureHeader(hdr.SignatureHeader)
	if err != nil {
		return nil, nil, err
	}

	if !bytes.Equal(signerBytes, shdr.Creator) {
		return nil, nil, errors.New("signer must be the same as the one referenced in the header")
	}

	// ensure that all actions are bitwise equal and that they are successful
	var a1 []byte
	for n, r := range resps {
		if r.ResponseStatus() < 200 || r.ResponseStatus() >= 400 {
			return nil, nil, errors.Errorf("proposal response was not successful, error code %d, msg %s", r.ResponseStatus(), r.ResponseMessage())
		}

		if n == 0 {
			a1 = r.Payload()
			continue
		}

		if !bytes.Equal(a1, r.Payload()) {
			return nil, nil, errors.Errorf("ProposalResponsePayloads do not match: response [0] [len=%d, sha256=%s] != response [%d] [len=%d, sha256=%s]",
				len(a1), logging.SHA256Base64(a1), n, len(r.Payload()), logging.SHA256Base64(r.Payload()))
		}
	}

	// fill endorsements
	endorsements := make([]*pb.Endorsement, len(resps))
	for n, r := range resps {
		endorsements[n] = &pb.Endorsement{
			Endorser:  r.Endorser(),
			Signature: r.EndorserSignature(),
		}
	}

	// create ChaincodeEndorsedAction
	cea := &pb.ChaincodeEndorsedAction{ProposalResponsePayload: resps[0].Payload(), Endorsements: endorsements}

	// obtain the bytes of the proposal payload that will go to the transaction
	propPayloadBytes, err := GetBytesProposalPayloadForTx(pPayl)
	if err != nil {
		return nil, nil, err
	}

	// serialize the chaincode action payload
	actionPayload := &pb.ChaincodeActionPayload{ChaincodeProposalPayload: propPayloadBytes, Action: cea}
	capBytes, err := GetBytesChaincodeActionPayload(actionPayload)
	if err != nil {
		return nil, nil, err
	}

	// create a transaction
	taa := &pb.TransactionAction{Header: hdr.SignatureHeader, Payload: capBytes}
	taas := make([]*pb.TransactionAction, 1)
	taas[0] = taa
	tx := &pb.Transaction{Actions: taas}

	// serialize the tx
	txBytes, err := GetBytesTransaction(tx)
	if err != nil {
		return nil, nil, err
	}

	return hdr, txBytes, nil
}

type signer interface {
	Sign(message []byte) ([]byte, error)
}

// CreateEnvelope creates a signed envelope from the passed header and data
func CreateEnvelope(signer signer, hdr *cb.Header, data []byte) (*cb.Envelope, error) {
	// create the payload
	payl := &cb.Payload{Header: hdr, Data: data}
	paylBytes, err := GetBytesPayload(payl)
	if err != nil {
		return nil, err
	}

	// sign the payload
	sig, err := signer.Sign(paylBytes)
	if err != nil {
		return nil, err
	}

	// here's the envelope
	return &cb.Envelope{Payload: paylBytes, Signature: sig}, nil
}
