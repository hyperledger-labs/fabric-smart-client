/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sdk

import (
	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/fns"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// newFNSProvider is the dig constructor for *fns.FSNProvider. Drivers is populated from every
// value provided into fns.DriversGroup, which may be empty. It fails if two drivers share
// a name.
func newFNSProvider(in struct {
	dig.In
	ConfigService fns.DynamicConfigService
	Drivers       []fns.NamedDriver `group:"fabric-platform-drivers"`
},
) (*fns.FSNProvider, error) {
	seen := map[string]bool{}
	for _, d := range in.Drivers {
		if seen[d.Name] {
			return nil, errors.Errorf("two Fabric platform drivers are named [%s] in the %s group", d.Name, fns.DriversGroup)
		}
		seen[d.Name] = true
	}
	return fns.NewFSNProvider(in.ConfigService, in.Drivers, nil)
}
