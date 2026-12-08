/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
	dbdriver "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
)

var logger = logging.MustGetLogger()

type ChannelProvider interface {
	Channel(name string) (driver.Channel, error)
}

type request struct {
	id string
}

func (r *request) ID() string {
	return r.id
}

type processorManager struct {
	mu                sync.RWMutex
	channelProvider   ChannelProvider
	defaultProcessor  driver.Processor
	processors        map[string]driver.Processor
	channelProcessors map[string]map[string]driver.Processor
}

func NewProcessorManager(
	channelProvider ChannelProvider,
	defaultProcessor driver.Processor,
) *processorManager {
	return &processorManager{
		channelProvider:   channelProvider,
		defaultProcessor:  defaultProcessor,
		processors:        map[string]driver.Processor{},
		channelProcessors: map[string]map[string]driver.Processor{},
	}
}

func (r *processorManager) ProcessByID(ctx context.Context, channel string, txID dbdriver.TxID) error {
	logger.DebugfContext(ctx, "process transaction [%s,%s]", channel, txID)
	defer logger.DebugfContext(ctx, "Done process by id")

	ch, err := r.channelProvider.Channel(channel)
	if err != nil {
		return errors.Wrapf(err, "failed getting channel [%s]", ch)
	}

	req := &request{id: txID}
	logger.Debugf("load transaction content [%s,%s]", channel, txID)

	envExists, err := ch.EnvelopeService().Exists(ctx, txID)
	if err != nil {
		return errors.WithMessagef(err, "cannot check envelope for [%s,%s]", channel, txID)
	}

	var rws driver.RWSet
	var tx driver.ProcessTransaction
	switch {
	case envExists:
		rws, tx, err = ch.RWSetLoader().GetRWSetFromEvn(ctx, txID)
	case ch.TransactionService().Exists(ctx, txID):
		rws, tx, err = ch.RWSetLoader().GetRWSetFromETx(ctx, txID)
	default:
		logger.DebugfContext(ctx, "no entry found for [%s,%s]", channel, txID)
		return nil
	}
	if err != nil {
		return errors.Wrapf(err, "failed extraction for [%s,%s]", channel, txID)
	}
	defer rws.Done()

	logger.Debugf("process transaction namespaces [%s,%s,%d]", channel, txID, len(rws.Namespaces()))
	for _, ns := range rws.Namespaces() {
		logger.Debugf("process transaction namespace [%s,%s,%s]", channel, txID, ns)

		// TODO: search channel first
		p, ok := r.processor(ns)
		if ok {
			logger.Debugf("process transaction namespace, using custom processor [%s,%s,%s]", channel, txID, ns)
			if err := p.Process(ctx, req, tx, rws, ns); err != nil {
				return err
			}
		} else {
			logger.Debugf("process transaction namespace, resorting to default processor [%s,%s,%s]", channel, txID, ns)
			if defaultProcessor := r.defaultProcessorOrNil(); defaultProcessor != nil {
				if err := defaultProcessor.Process(ctx, req, tx, rws, ns); err != nil {
					return err
				}
			}
			logger.Debugf("no processors found for namespace [%s,%s,%s]", channel, txID, ns)
		}
	}
	return nil
}

// processor returns the processor registered for ns, if any.
func (r *processorManager) processor(ns string) (driver.Processor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.processors[ns]
	return p, ok
}

// defaultProcessorOrNil returns the default processor, or nil when none is set.
func (r *processorManager) defaultProcessorOrNil() driver.Processor {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.defaultProcessor
}

func (r *processorManager) AddProcessor(ns string, processor driver.Processor) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.processors[ns] = processor
	return nil
}

func (r *processorManager) SetDefaultProcessor(processor driver.Processor) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.defaultProcessor = processor
	return nil
}

func (r *processorManager) AddChannelProcessor(channel, ns string, processor driver.Processor) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.channelProcessors[channel] == nil {
		r.channelProcessors[channel] = map[string]driver.Processor{}
	}
	r.channelProcessors[channel][ns] = processor
	return nil
}
