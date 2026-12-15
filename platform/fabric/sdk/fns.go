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
// value provided into PlatformDriversGroup, which may be empty. It fails if two drivers share
// a name.
func newFNSProvider(in struct {
	dig.In
	ConfigService fns.DynamicConfigService
	Drivers       []fns.NamedDriver `group:"fabric-platform-drivers"`
},
) (*fns.FSNProvider, error) {
	if name, dup := firstDuplicate(in.Drivers, func(d fns.NamedDriver) string { return d.Name }); dup {
		return nil, errors.Errorf("two Fabric platform drivers are named [%s] in the %s group", name, PlatformDriversGroup)
	}
	return fns.NewFSNProvider(in.ConfigService, in.Drivers, nil)
}

// firstDuplicate returns the first name of items, as name gives it, that an earlier item
// already had, and true; or the zero value and false if every name is distinct.
func firstDuplicate[T any, N comparable](items []T, name func(T) N) (N, bool) {
	seen := make(map[N]struct{}, len(items))
	for _, it := range items {
		n := name(it)
		if _, ok := seen[n]; ok {
			return n, true
		}
		seen[n] = struct{}{}
	}
	var zero N
	return zero, false
}
