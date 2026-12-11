/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

type Loader struct {
	Network            string
	Channel            string
	EnvelopeService    driver.EnvelopeService
	TransactionService driver.EndorserTransactionService
	TransactionManager driver.TransactionManager

	Vault   RWSetInspector
	handler RWSetPayloadHandler
}

func NewLoader(
	network string,
	channel string,
	envelopeService driver.EnvelopeService,
	transactionService driver.EndorserTransactionService,
	transactionManager driver.TransactionManager,
	vault RWSetInspector,
) *Loader {
	return &Loader{
		Network:            network,
		Channel:            channel,
		EnvelopeService:    envelopeService,
		TransactionService: transactionService,
		TransactionManager: transactionManager,
		Vault:              vault,
		handler:            NewEndorserTransactionHandler(network, channel, vault),
	}
}

func (l *Loader) GetRWSetFromEnv(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	logger.DebugfContext(ctx, "Get RWSet from evn")
	defer logger.DebugfContext(ctx, "Got RWSet from evn")

	if ok, err := l.EnvelopeService.Exists(ctx, txID); err != nil {
		return nil, nil, errors.WithMessagef(err, "cannot check envelope [%s]", txID)
	} else if !ok {
		return nil, nil, errors.Errorf("envelope does not exist for [%s]", txID)
	}

	rawEnv, err := l.EnvelopeService.LoadEnvelope(ctx, txID)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "cannot load envelope [%s]", txID)
	}
	logger.Debugf("unmarshal envelope [%s,%s]", l.Channel, txID)
	env := &cb.Envelope{}
	err = proto.Unmarshal(rawEnv, env)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed unmarshalling envelope [%s]", txID)
	}
	logger.Debugf("unpack envelope [%s,%s]", l.Channel, txID)

	payl, err := protoutil.UnmarshalPayload(env.Payload)
	if err != nil {
		return nil, nil, errors.Wrap(err, "VSCC error: GetPayload failed")
	}

	chdr, err := protoutil.UnmarshalChannelHeader(payl.GetHeader().GetChannelHeader())
	if err != nil {
		return nil, nil, err
	}
	if chdr.ChannelId != l.Channel {
		return nil, nil, errors.Errorf("channel mismatch, expected [%s], got [%s]", l.Channel, chdr.ChannelId)
	}

	if cb.HeaderType(chdr.Type) == cb.HeaderType_ENDORSER_TRANSACTION {
		return l.handler.Load(ctx, payl, chdr)
	}
	return nil, nil, errors.Errorf("header type not supported, provided type %d", chdr.Type)
}

func (l *Loader) GetRWSetFromETx(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	logger.DebugfContext(ctx, "Get RWSet from etx")
	defer logger.DebugfContext(ctx, "Got RWSet from etx")

	if !l.TransactionService.Exists(ctx, txID) {
		return nil, nil, errors.Errorf("transaction does not exist for [%s]", txID)
	}

	raw, err := l.TransactionService.LoadTransaction(ctx, txID)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "cannot load etx [%s]", txID)
	}
	tx, err := l.TransactionManager.NewTransactionFromBytes(ctx, l.Channel, raw)
	if err != nil {
		return nil, nil, err
	}
	rws, err := tx.GetRWSet(ctx)
	if err != nil {
		return nil, nil, err
	}
	return rws, tx, nil
}

func (l *Loader) GetInspectingRWSetFromEnv(ctx context.Context, txID driver.TxID, envelopeRaw []byte) (driver.RWSet, driver.ProcessTransaction, error) {
	logger.DebugfContext(ctx, "unmarshal envelope [%s,%s]", l.Channel, txID)
	env := &cb.Envelope{}
	err := proto.Unmarshal(envelopeRaw, env)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed unmarshalling envelope [%s]", txID)
	}
	logger.Debugf("unpack envelope [%s,%s]", l.Channel, txID)
	upe, err := UnpackEnvelope(l.Network, env)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "failed unpacking envelope [%s]", txID)
	}
	if upe.Ch != l.Channel {
		return nil, nil, errors.Errorf("channel mismatch, expected [%s], got [%s]", l.Channel, upe.Ch)
	}
	logger.Debugf("retrieve rws [%s,%s]", l.Channel, txID)

	rws, err := l.Vault.InspectRWSet(ctx, upe.Results)
	if err != nil {
		return nil, nil, err
	}

	return rws, upe, nil
}
