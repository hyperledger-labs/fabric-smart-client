/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package lookup gets a service from a driver.Provider by its type.
package lookup

import (
	"reflect"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// Get returns the service of sp that GetService finds for the type T. When sp has
// none, it returns sp's error wrapped with the name of T; when sp returns a service
// that is not a T, it returns an "unexpected service type" error.
func Get[T any](sp driver.Provider) (T, error) {
	var zero T
	typ := reflect.TypeFor[T]()
	s, err := sp.GetService(typ)
	if err != nil {
		return zero, errors.Wrapf(err, "failed getting service [%s]", typ)
	}
	t, ok := s.(T)
	if !ok {
		return zero, errors.Errorf("unexpected service type [%T], want [%s]", s, typ)
	}
	return t, nil
}
