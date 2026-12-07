/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fabric

import (
	"github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/fabricutils"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

// UnmarshalTx unmarshals a transaction as a block carries it into its envelope, the
// envelope's payload and the payload's channel header.
func UnmarshalTx(tx []byte) (*common.Envelope, *common.Payload, *common.ChannelHeader, error) {
	return fabricutils.UnmarshalTx(tx)
}

// CreateEnvelope returns an envelope whose payload carries hdr and data, signed by signer.
func CreateEnvelope(signer Signer, hdr *common.Header, data []byte) (*common.Envelope, error) {
	return fabricutils.CreateEnvelope(signer, hdr, data)
}

// EndorserTransactionReadWriteSet returns the read-write set of the endorser transaction
// that payl carries on network, chdr being payl's channel header, as [UnmarshalTx] returns
// them.
func EndorserTransactionReadWriteSet(network string, payl *common.Payload, chdr *common.ChannelHeader) (driver.ReadWriteSet, error) {
	return rwset.NewEndorserTransactionReader(network).Read(payl, chdr)
}
