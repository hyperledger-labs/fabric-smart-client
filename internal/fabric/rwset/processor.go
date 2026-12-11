/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package rwset

import (
	"context"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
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

func (m *processorManager) ProcessByID(ctx context.Context, channel string, txID driver.TxID) error {
	logger.DebugfContext(ctx, "process transaction [%s,%s]", channel, txID)
	defer logger.DebugfContext(ctx, "Done process by id")

	ch, err := m.channelProvider.Channel(channel)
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
		rws, tx, err = ch.RWSetLoader().GetRWSetFromEnv(ctx, txID)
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
		p, ok := m.processor(ns)
		if ok {
			logger.Debugf("process transaction namespace, using custom processor [%s,%s,%s]", channel, txID, ns)
			if err := p.Process(ctx, req, tx, rws, ns); err != nil {
				return err
			}
		} else {
			logger.Debugf("process transaction namespace, resorting to default processor [%s,%s,%s]", channel, txID, ns)
			if defaultProcessor := m.defaultProcessorOrNil(); defaultProcessor != nil {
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
func (m *processorManager) processor(ns string) (driver.Processor, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p, ok := m.processors[ns]
	return p, ok
}

// defaultProcessorOrNil returns the default processor, or nil when none is set.
func (m *processorManager) defaultProcessorOrNil() driver.Processor {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.defaultProcessor
}

func (m *processorManager) AddProcessor(ns string, processor driver.Processor) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.processors[ns] = processor
	return nil
}

func (m *processorManager) SetDefaultProcessor(processor driver.Processor) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.defaultProcessor = processor
	return nil
}

func (m *processorManager) AddChannelProcessor(channel, ns string, processor driver.Processor) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.channelProcessors[channel] == nil {
		m.channelProcessors[channel] = map[string]driver.Processor{}
	}
	m.channelProcessors[channel][ns] = processor
	return nil
}
