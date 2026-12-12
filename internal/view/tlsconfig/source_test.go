/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tlsconfig_test

import (
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/tlsconfig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
)

// The configuration service must satisfy Source, or every consumer needs an adapter.
var _ tlsconfig.ConfigSource = (*config.Service)(nil)
