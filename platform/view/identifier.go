/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package view

import (
	"reflect"
	"sync"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

var (
	identifierCache sync.Map
	nameCache       sync.Map
)

// GetIdentifier returns the identifier of f's type: its package path and name, such as
// "github.com/org/app/views/Transfer". A pointer type has the identifier of the type it points
// to.
func GetIdentifier(f View) string {
	return cached(&identifierCache, f, func(t reflect.Type) string { return t.PkgPath() + "/" + t.Name() })
}

// GetName returns the name of f's type, such as "Transfer". A pointer type has the name of the
// type it points to.
func GetName(f View) string {
	return cached(&nameCache, f, reflect.Type.Name)
}

func cached(cache *sync.Map, f View, of func(reflect.Type) string) string {
	if f == nil {
		return "<nil view>"
	}
	t := reflect.TypeOf(f)
	if v, ok := cache.Load(t); ok {
		s, ok := v.(string)
		if !ok {
			panic(errors.Errorf("unexpected cached value type [%T]", v))
		}
		return s
	}
	ptr := t
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	s := of(t)
	cache.Store(ptr, s)
	return s
}
