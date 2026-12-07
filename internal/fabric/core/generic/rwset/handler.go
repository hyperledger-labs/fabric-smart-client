/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/base/vault"
	gvault "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/vault"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type endorserTransactionHandler struct {
	network, channel string
	v                driver.RWSetInspector
}

func NewEndorserTransactionHandler(network, channel string, v driver.RWSetInspector) driver.RWSetPayloadHandler {
	return &endorserTransactionHandler{network: network, channel: channel, v: v}
}

func (h *endorserTransactionHandler) Load(payl *common.Payload, chdr *common.ChannelHeader) (driver.RWSet, driver.ProcessTransaction, error) {
	upe, err := UnpackEnvelopeFromPayloadAndCHHeader(h.network, payl, chdr)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed unpacking envelope [%s]", chdr.TxId)
	}

	logger.Debugf("retrieve rws [%s,%s]", h.channel, chdr.TxId)

	rws, err := h.v.NewRWSetFromBytes(context.Background(), chdr.TxId, upe.Results)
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
		populator: gvault.NewPopulator(),
	}
}

func (h *endorserTransactionReader) Read(payl *common.Payload, chdr *common.ChannelHeader) (driver.ReadWriteSet, error) {
	upe, err := UnpackEnvelopeFromPayloadAndCHHeader(h.network, payl, chdr)
	if err != nil {
		return driver.ReadWriteSet{}, errors.Wrapf(err, "failed unpacking envelope [%s]", chdr.TxId)
	}

	logger.Debugf("retrieve rws [%s,%s]", h.network, chdr.TxId)

	return h.populator.Populate(upe.Results)
}
