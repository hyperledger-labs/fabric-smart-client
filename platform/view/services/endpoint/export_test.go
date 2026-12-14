/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package endpoint

// InfoOf returns the ResolverInfo r was built from.
func InfoOf(r *Resolver) ResolverInfo { return r.info }

// PkiResolve returns the PKI ID of resolver, extracting and caching it on first use.
func PkiResolve(s *Service, resolver *Resolver) []byte { return s.pkiResolve(resolver) }
