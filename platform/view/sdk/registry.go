/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	internalview "github.com/hyperledger-labs/fabric-smart-client/internal/view/services/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
)

// NewServiceRegistry returns a new, empty driver.Registry, as a node builds one to pass to
// Compose or NewBase. Its GetService matches as view.ServiceProvider describes and
// returns the first registered service that matches.
func NewServiceRegistry() driver.Registry {
	return internalview.NewServiceProvider()
}
