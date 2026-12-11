/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
)

// newFNSProvider is the dig constructor for *fns.FSNProvider. Drivers is populated from every
// value provided into the "fabric-platform-drivers" dig group, which may be empty.
func newFNSProvider(in struct {
	dig.In
	ConfigService fns.DynamicConfigService
	Drivers       []fns.NamedDriver `group:"fabric-platform-drivers"`
},
) (*fns.FSNProvider, error) {
	return fns.NewFSNProvider(in.ConfigService, in.Drivers, nil)
}
