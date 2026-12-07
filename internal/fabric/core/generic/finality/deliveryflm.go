/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package finality

import (
	"context"

	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/committer"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/fabricutils"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/core/generic/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric"
	fdriver "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/services/delivery"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

type ListenerManager[T delivery.EventInfo] interface {
	AddEventListener(txID string, e delivery.ListenerEntry[T]) error
	RemoveEventListener(txID string, e delivery.ListenerEntry[T]) error
}

type txInfo struct {
	txID    driver.TxID
	status  fdriver.ValidationCode
	message string
}

func (i txInfo) ID() delivery.EventID {
	return i.txID
}

type deliveryListenerEntry struct {
	l fabric.FinalityListener
}

func (*deliveryListenerEntry) Namespace() driver.Namespace {
	return ""
}

func (e *deliveryListenerEntry) OnStatus(ctx context.Context, info txInfo) {
	e.l.OnStatus(ctx, info.txID, info.status, info.message)
}

func (e *deliveryListenerEntry) Equals(other delivery.ListenerEntry[txInfo]) bool {
	o, ok := other.(*deliveryListenerEntry)
	return ok && o.l == e.l
}

func NewDeliveryFLM(ctx context.Context, logger logging.Logger, config delivery.ListenerManagerConfig, network string, ch *fabric.Channel) (*deliveryListenerManager, error) {
	mapper := &txInfoMapper{logger: logger, network: network}
	chDelivery := ch.Delivery()
	queryService := &DeliveryScanQueryByID[txInfo]{Logger: logger, Delivery: chDelivery, Mapper: mapper}
	flm, err := delivery.NewListenerManager[txInfo](ctx, logger, config, chDelivery, queryService, &noop.Tracer{}, mapper)
	if err != nil {
		return nil, err
	}
	return &deliveryListenerManager{flm}, nil
}

type deliveryListenerManager struct {
	flm ListenerManager[txInfo]
}

func (m *deliveryListenerManager) AddFinalityListener(txID string, listener fabric.FinalityListener) error {
	return m.flm.AddEventListener(txID, &deliveryListenerEntry{listener})
}

func (m *deliveryListenerManager) RemoveFinalityListener(txID string, listener fabric.FinalityListener) error {
	return m.flm.RemoveEventListener(txID, &deliveryListenerEntry{listener})
}

type txInfoMapper struct {
	network string
	logger  logging.Logger
}

func (m *txInfoMapper) MapTxData(ctx context.Context, tx []byte, block *common.BlockMetadata, blockNum driver.BlockNum, txNum driver.TxNum) (map[driver.Namespace]txInfo, error) {
	_, payl, chdr, err := fabricutils.UnmarshalTx(tx)
	if err != nil {
		return nil, errors.Wrapf(err, "failed unmarshaling tx [%d:%d]", blockNum, txNum)
	}
	if common.HeaderType(chdr.Type) != common.HeaderType_ENDORSER_TRANSACTION {
		m.logger.Warnf("Type of TX [%d:%d] is [%d]. Skipping...", blockNum, txNum, chdr.Type)
		return nil, nil
	}
	rwSet, err := rwset.NewEndorserTransactionReader(m.network).Read(payl, chdr)
	if err != nil {
		return nil, errors.Wrap(err, "failed extracting rwset")
	}
	_, finalityEvent, err := committer.MapFinalityEvent(ctx, block, txNum, chdr.TxId)
	if err != nil {
		return nil, errors.Wrap(err, "failed mapping finality event")
	}

	txInfos := make(map[driver.Namespace]txInfo, len(rwSet.Writes))
	m.logger.Debugf("TX [%s] has %d namespaces", chdr.TxId, len(rwSet.Writes))
	for ns, write := range rwSet.Writes {
		m.logger.Debugf("TX [%s:%s] has %d writes", chdr.TxId, ns, len(write))
		txInfos[ns] = txInfo{
			txID:    chdr.TxId,
			status:  finalityEvent.ValidationCode,
			message: finalityEvent.ValidationMessage,
		}
	}
	return txInfos, nil
}

func (*txInfoMapper) MapProcessedTx(tx *fabric.ProcessedTransaction) ([]txInfo, error) {
	status, message := fdriver.MapValidationCode(tx.ValidationCode())
	return []txInfo{{
		txID:    tx.TxID(),
		status:  status,
		message: message,
	}}, nil
}
