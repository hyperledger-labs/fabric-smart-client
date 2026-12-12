/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"
	"strings"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"go.opentelemetry.io/otel/trace"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/protoutil"
	frwset "github.com/hyperledger-labs/fabric-smart-client/internal/fabric/rwset"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

var logger = logging.MustGetLogger()

// Loader reconstructs read-write sets of Chaguar transactions from stored envelopes and
// endorser transactions. Chaguar envelopes are always of type HeaderType_MESSAGE and the
// loader decodes them itself; it does not dispatch to pluggable payload handlers.
type Loader struct {
	Network            string
	Channel            string
	EnvelopeService    driver.EnvelopeService
	TransactionService driver.EndorserTransactionService
	TransactionManager driver.TransactionManager

	Vault frwset.RWSetInspector
}

func NewLoader(
	network string,
	channel string,
	envelopeService driver.EnvelopeService,
	transactionService driver.EndorserTransactionService,
	transactionManager driver.TransactionManager,
	vault frwset.RWSetInspector,
) driver.RWSetLoader {
	return &Loader{
		Network:            network,
		Channel:            channel,
		EnvelopeService:    envelopeService,
		TransactionService: transactionService,
		TransactionManager: transactionManager,
		Vault:              vault,
	}
}

func (l *Loader) GetRWSetFromEnv(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	span := trace.SpanFromContext(ctx)
	span.AddEvent("start_get_rwset_from_evn")
	defer span.AddEvent("end_get_rwset_from_evn")

	if ok, err := l.EnvelopeService.Exists(ctx, txID); err != nil {
		return nil, nil, errors.WithMessagef(err, "cannot check envelope [%s]", txID)
	} else if !ok {
		return nil, nil, errors.Errorf("envelope does not exists for [txID=%s]", txID)
	}

	rawEnv, err := l.EnvelopeService.LoadEnvelope(ctx, txID)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "load envelope [txID=%s]", txID)
	}

	payl, chdr, err := l.unmarshalEnvelope(txID, rawEnv)
	if err != nil {
		return nil, nil, errors.Wrap(err, "unmarshal payload and channel header")
	}

	rws, err := l.Vault.NewRWSetFromBytes(ctx, chdr.TxId, payl.Data)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "create new rws for [txID=%s]", chdr.TxId)
	}

	var function string
	if anyKeyContains(rws, "initialized") {
		function = "init"
	}

	logger.Debugf("retrieved processed transaction from envelope [txID=%s] [function=%s]", txID, function)
	pt := &processedTransaction{
		network:  l.Network,
		channel:  chdr.ChannelId,
		id:       chdr.TxId,
		function: function,
	}

	return rws, pt, nil
}

func (l *Loader) GetRWSetFromETx(ctx context.Context, txID driver.TxID) (driver.RWSet, driver.ProcessTransaction, error) {
	span := trace.SpanFromContext(ctx)
	span.AddEvent("start_get_rwset_from_etx")
	defer span.AddEvent("end_get_rwset_from_etx")

	if !l.TransactionService.Exists(ctx, txID) {
		return nil, nil, errors.Errorf("transaction does not exists for [txID=%s]", txID)
	}

	raw, err := l.TransactionService.LoadTransaction(ctx, txID)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "cannot load etx [txID=%s]", txID)
	}

	tx, err := l.TransactionManager.NewTransactionFromBytes(ctx, l.Channel, raw)
	if err != nil {
		return nil, nil, errors.Wrap(err, "new transaction from bytes")
	}

	rws, err := tx.GetRWSet(ctx)
	if err != nil {
		return nil, nil, errors.Wrap(err, "get rwset")
	}

	return rws, tx, nil
}

func (l *Loader) GetInspectingRWSetFromEnv(ctx context.Context, txID driver.TxID, envelopeRaw []byte) (driver.RWSet, driver.ProcessTransaction, error) {
	span := trace.SpanFromContext(ctx)
	span.AddEvent("start_get_inspecting_rwset_from_evn")
	defer span.AddEvent("end_get_inspecting_rwset_from_evn")

	logger.Debugf("retrieve rwset from envelope [channel=%s] [txID=%s]", l.Channel, txID)

	payl, chdr, err := l.unmarshalEnvelope(txID, envelopeRaw)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "cannot unmarshal envelope [txID=%s]", txID)
	}

	rws, err := l.Vault.InspectRWSet(ctx, payl.Data)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "cannot inspect rwset for [txID=%s]", txID)
	}

	var function string
	if anyKeyContains(rws, "initialized") {
		function = "init"
	}

	logger.Debugf("retrieved inspecting processed transaction from env [txID=%s] [function=%s]", txID, function)
	pt := &processedTransaction{
		network:  l.Network,
		channel:  chdr.ChannelId,
		id:       chdr.TxId,
		function: function,
	}

	return rws, pt, nil
}

// unmarshalEnvelope parses raw and checks that it is a Chaguar transaction envelope for
// txID on the loader's channel.
func (l *Loader) unmarshalEnvelope(txID driver.TxID, raw []byte) (*cb.Payload, *cb.ChannelHeader, error) {
	_, payl, chdr, err := protoutil.UnmarshalTx(raw)
	if err != nil {
		return nil, nil, err
	}
	if cb.HeaderType(chdr.Type) != cb.HeaderType_MESSAGE {
		return nil, nil, errors.Errorf("unsupported header type %v, expected %v", cb.HeaderType(chdr.Type), cb.HeaderType_MESSAGE)
	}
	if txID != chdr.TxId {
		return nil, nil, errors.Errorf("txID mismatch in channel header, expected=%s, actual=%s", txID, chdr.TxId)
	}
	if l.Channel != chdr.ChannelId {
		return nil, nil, errors.Errorf("channel mismatch in channel header, expected=%s, actual=%s", l.Channel, chdr.ChannelId)
	}
	return payl, chdr, nil
}

func anyKeyContains(rws driver.RWSet, substr string) bool {
	for _, ns := range rws.Namespaces() {
		for pos := range rws.NumReads(ns) {
			if k, err := rws.GetReadKeyAt(ns, pos); err == nil && strings.Contains(k, substr) {
				return true
			}
		}
	}
	return false
}

type processedTransaction struct {
	network  string
	channel  string
	id       string
	function string
	params   []string
}

func (pt *processedTransaction) Network() string {
	return pt.network
}

func (pt *processedTransaction) Channel() string {
	return pt.channel
}

func (pt *processedTransaction) ID() string {
	return pt.id
}

func (pt *processedTransaction) FunctionAndParameters() (string, []string) {
	return pt.function, pt.params
}
