/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// NewServiceRegistry lets code outside the view platform build a registry without importing
// the internal view service provider it wraps.
func TestNewServiceRegistry(t *testing.T) {
	t.Parallel()
	r := sdk.NewServiceRegistry()

	svc := &struct{}{}
	require.NoError(t, r.RegisterService(svc))

	got, err := r.GetService(svc)
	require.NoError(t, err)
	require.Same(t, svc, got)

	_, err = r.GetService(new(int))
	require.Error(t, err)
}
