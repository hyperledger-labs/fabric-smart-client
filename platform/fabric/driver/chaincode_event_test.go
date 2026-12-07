/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package driver_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/driver"
)

func TestChaincodeEventTopicAndMessage(t *testing.T) {
	t.Parallel()
	event := &driver.ChaincodeEvent{ChaincodeID: "mycc"}
	require.Equal(t, "mycc", event.Topic())
	require.Same(t, event, event.Message())
}
