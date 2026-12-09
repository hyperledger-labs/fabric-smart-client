/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package p2p

import "time"

// SanitizeDetail exposes sanitizeDetail to the external test package.
var SanitizeDetail = sanitizeDetail

// PendingRejections returns the number of rejections of peer that hold a slot.
func PendingRejections(s *Service, peer string) int {
	s.inflightMu.Lock()
	defer s.inflightMu.Unlock()
	return s.inflight[peer].rejections
}

// WithAuthorizeTimeout sets the bound on a responder authorizer's call.
func WithAuthorizeTimeout(d time.Duration) Option {
	return func(s *Service) { s.authorizeTimeout = d }
}
