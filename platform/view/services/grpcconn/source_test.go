/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package grpcconn_test

import (
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
)

// The configuration service must satisfy Source, or every consumer needs an adapter.
var _ grpcconn.ConfigSource = (*config.Service)(nil)
