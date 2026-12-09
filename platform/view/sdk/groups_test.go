/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Each group constant names the group its Entry type provides into.
func TestGroupConstantsMatchEntryTags(t *testing.T) {
	t.Parallel()
	for group, entry := range map[string]reflect.Type{
		HostProvidersGroup:  reflect.TypeFor[HostProviderEntry](),
		PolicyCheckersGroup: reflect.TypeFor[PolicyCheckerEntry](),
		ReadinessGatesGroup: reflect.TypeFor[ReadinessGateEntry](),
		StoreOpenersGroup:   reflect.TypeFor[StoreOpenerEntry](),
		DBDriversGroup:      reflect.TypeFor[DBDriverEntry](),
		KMSDriversGroup:     reflect.TypeFor[KMSDriverEntry](),
	} {
		assert.Equal(t, group, entry.Field(1).Tag.Get("group"), entry.Name())
	}
}
