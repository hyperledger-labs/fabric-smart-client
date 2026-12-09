/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endpoint

// InfoOf returns the ResolverInfo r was built from.
func InfoOf(r *Resolver) ResolverInfo { return r.info }
