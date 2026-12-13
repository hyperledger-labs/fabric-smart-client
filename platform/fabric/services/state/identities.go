/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package state

import "github.com/hyperledger-labs/fabric-smart-client/platform/view"

// Identities is a list of identities.
type Identities []view.Identity

// Count returns the number of identities in the list
func (i Identities) Count() int {
	return len(i)
}

// Filter returns the identities for which f returns true, in order.
func (i Identities) Filter(f func(identity view.Identity) bool) Identities {
	res := []view.Identity{}
	for _, identity := range i {
		if f(identity) {
			res = append(res, identity)
		}
	}
	return res
}

// Others returns the identities not equal to me, in order.
func (i Identities) Others(me view.Identity) Identities {
	res := []view.Identity{}
	for _, identity := range i {
		if identity.Equal(me) {
			continue
		}
		res = append(res, identity)
	}
	return res
}

// Match returns true if ids has as many identities as this set and each of them is in this
// set, in any order. Repeated identities are not counted: ids [a, a] matches the set [a, b].
func (i Identities) Match(ids []view.Identity) bool {
	if len(ids) != len(i) {
		return false
	}
	for _, id := range ids {
		found := false
		for _, identity := range i {
			if identity.Equal(id) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	return true
}

// Contain reports whether id is in the list.
func (i Identities) Contain(id view.Identity) bool {
	for _, identity := range i {
		if identity.Equal(id) {
			return true
		}
	}
	return false
}
