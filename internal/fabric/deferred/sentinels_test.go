/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package deferred_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/deferred"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestDeferredReturnsDriverSentinels(t *testing.T) {
	t.Parallel()

	empty := deferred.NewHolder[string]("empty")
	_, err := empty.Get()
	require.True(t, errors.Is(err, driver.ErrNotInitialized), "got [%v]", err)

	rejected := deferred.NewHolder[string]("rejected")
	require.Error(t, rejected.Update(func(string, bool) (string, error) { return "", errors.New("bad block") }))
	_, err = rejected.Get()
	require.True(t, errors.Is(err, driver.ErrConfigRejected), "got [%v]", err)
}
