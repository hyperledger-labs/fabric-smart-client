/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// UnmarshalTx unmarshals a transaction as a block carries it into its envelope, the
// envelope's payload and the payload's channel header.
func UnmarshalTx(tx []byte) (*cb.Envelope, *cb.Payload, *cb.ChannelHeader, error) {
	return protoutil.UnmarshalTx(tx)
}

// CreateEnvelope returns an envelope whose payload carries hdr and data, signed by signer.
func CreateEnvelope(signer view.Signer, hdr *cb.Header, data []byte) (*cb.Envelope, error) {
	return protoutil.CreateEnvelope(signer, hdr, data)
}

// EndorserTransactionReadWriteSet returns, as a read-only [ReadWriteSet], the read-write set
// of the endorser transaction that payl carries on network, chdr being payl's channel
// header, as [UnmarshalTx] returns them.
func EndorserTransactionReadWriteSet(network string, payl *cb.Payload, chdr *cb.ChannelHeader) (ReadWriteSet, error) {
	upe, err := rwset.UnpackEnvelopeFromPayloadAndCHHeader(network, payl, chdr)
	if err != nil {
		return ReadWriteSet{}, errors.Wrapf(err, "failed unpacking envelope [%s]", chdr.TxId)
	}
	rws, err := vault.NewPopulator().Populate(upe.Results)
	if err != nil {
		return ReadWriteSet{}, errors.WithMessagef(err, "failed populating read-write set [%s]", chdr.TxId)
	}
	return ReadWriteSet{rws: rws}, nil
}
