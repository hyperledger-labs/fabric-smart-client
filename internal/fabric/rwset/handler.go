/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type endorserTransactionHandler struct {
	network, channel string
	v                RWSetInspector
}

func NewEndorserTransactionHandler(network, channel string, v RWSetInspector) RWSetPayloadHandler {
	return &endorserTransactionHandler{network: network, channel: channel, v: v}
}

func (h *endorserTransactionHandler) Load(ctx context.Context, payl *cb.Payload, chdr *cb.ChannelHeader) (driver.RWSet, driver.ProcessTransaction, error) {
	upe, err := UnpackEnvelopeFromPayloadAndCHHeader(h.network, payl, chdr)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed unpacking envelope [%s]", chdr.TxId)
	}

	logger.Debugf("retrieve rws [%s,%s]", h.channel, chdr.TxId)

	rws, err := h.v.NewRWSetFromBytes(ctx, chdr.TxId, upe.Results)
	if err != nil {
		return nil, nil, err
	}
	return rws, upe, nil
}

type endorserTransactionReader struct {
	network   string
	populator vault.Populator
}

func NewEndorserTransactionReader(network string) *endorserTransactionReader {
	return &endorserTransactionReader{
		network:   network,
		populator: vault.NewPopulator(),
	}
}

func (r *endorserTransactionReader) Read(payl *cb.Payload, chdr *cb.ChannelHeader) (driver.ReadWriteSet, error) {
	upe, err := UnpackEnvelopeFromPayloadAndCHHeader(r.network, payl, chdr)
	if err != nil {
		return driver.ReadWriteSet{}, errors.Wrapf(err, "failed unpacking envelope [%s]", chdr.TxId)
	}

	logger.Debugf("retrieve rws [%s,%s]", r.network, chdr.TxId)

	return r.populator.Populate(upe.Results)
}
