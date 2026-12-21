/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sig

import (
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

var logger = logging.MustGetLogger()

// MultiplexDeserializer is a [driver.SigDeserializer] that tries the
// deserializers added with [MultiplexDeserializer.AddDeserializer] in turn. It is safe for concurrent
// use.
type MultiplexDeserializer struct {
	deserializersMutex sync.RWMutex
	deserializers      []driver.SigDeserializer
}

// NewMultiplexDeserializer returns a MultiplexDeserializer with no deserializers.
func NewMultiplexDeserializer() *MultiplexDeserializer {
	return &MultiplexDeserializer{
		deserializers: []driver.SigDeserializer{},
	}
}

// AddDeserializer appends newD to the deserializers the MultiplexDeserializer tries, in the
// order they were added.
func (d *MultiplexDeserializer) AddDeserializer(newD driver.SigDeserializer) {
	d.deserializersMutex.Lock()
	d.deserializers = append(d.deserializers, newD)
	d.deserializersMutex.Unlock()
}

// DeserializeVerifier returns the verifier of the first deserializer that deserializes raw,
// or an error listing the error of each deserializer.
func (d *MultiplexDeserializer) DeserializeVerifier(raw []byte) (view.Verifier, error) {
	var errs []error

	copyDeserial := d.threadSafeCopyDeserializers()
	for _, des := range copyDeserial {
		logger.Debugf("trying deserialization with [%v]", des)
		v, err := des.DeserializeVerifier(raw)
		if err == nil {
			logger.Debugf("trying deserialization with [%v] succeeded", des)
			return v, nil
		}

		logger.Debugf("trying deserialization with [%v] failed", des)
		errs = append(errs, err)
	}

	return nil, errors.Errorf("failed deserialization [%v]", errs)
}

// DeserializeSigner returns the signer of the first deserializer that deserializes raw, or
// an error listing the error of each deserializer.
func (d *MultiplexDeserializer) DeserializeSigner(raw []byte) (view.Signer, error) {
	var errs []error

	copyDeserial := d.threadSafeCopyDeserializers()
	for _, des := range copyDeserial {
		logger.Debugf("trying signer deserialization with [%s]", des)
		v, err := des.DeserializeSigner(raw)
		if err == nil {
			logger.Debugf("trying signer deserialization with [%s] succeeded", des)
			return v, nil
		}

		logger.Debugf("trying signer deserialization with [%s] failed [%s]", des, err)
		errs = append(errs, err)
	}

	return nil, errors.Errorf("failed signer deserialization [%v]", errs)
}

// Info returns the info of the first deserializer that reads raw and auditInfo,
// or an error listing the error of each deserializer.
func (d *MultiplexDeserializer) Info(raw, auditInfo []byte) (string, error) {
	var errs []error

	copyDeserial := d.threadSafeCopyDeserializers()
	for _, des := range copyDeserial {
		logger.Debugf("trying info deserialization with [%v]", des)
		v, err := des.Info(raw, auditInfo)
		if err == nil {
			logger.Debugf("trying info deserialization with [%v] succeeded", des)
			return v, nil
		}

		logger.Debugf("trying info deserialization with [%v] failed", des)
		errs = append(errs, err)
	}

	return "", errors.Errorf("failed info deserialization [%v]", errs)
}

func (d *MultiplexDeserializer) threadSafeCopyDeserializers() []driver.SigDeserializer {
	d.deserializersMutex.RLock()
	res := make([]driver.SigDeserializer, len(d.deserializers))
	copy(res, d.deserializers)
	d.deserializersMutex.RUnlock()
	return res
}
