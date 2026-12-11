/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package storagetest

import (
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/mock"
)

// Persistences returns persistences whose opts, under any name, are config.
// Other keys, such as fsc.id, are unset.
func Persistences[T any](config T) *driver.Persistences {
	cp := &mock.Config{}
	cp.UnmarshalKeyCalls(func(key string, val any) error {
		if !strings.HasSuffix(key, ".opts") {
			return nil
		}
		ptr, ok := val.(*T)
		if !ok {
			return errors.Errorf("unexpected target type [%T]", val)
		}
		*ptr = config
		return nil
	})
	return driver.NewPersistences(cp)
}

// MockTypeConfig returns a driver Config in which every persistence is defined with type typ
// and options config.
func MockTypeConfig[T any](typ driver.PersistenceType, config T) *mock.Config {
	cp := &mock.Config{}
	cp.IsSetReturns(true)
	cp.UnmarshalKeyCalls(func(key string, val any) error {
		if strings.Contains(key, "type") {
			typPtr, ok := val.(*driver.PersistenceType)
			if !ok {
				return errors.Errorf("unexpected target type [%T]", val)
			}
			*typPtr = typ
		} else if strings.Contains(key, "opts") {
			optsPtr, ok := val.(*T)
			if !ok {
				return errors.Errorf("unexpected target type [%T]", val)
			}
			*optsPtr = config
		}
		return nil
	})
	return cp
}
