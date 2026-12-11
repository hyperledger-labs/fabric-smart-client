/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package sqlstore

// ToEnvelope and ErrRoundTrip expose toEnvelope and errRoundTrip to the external tests,
// which import sqlstoretest and so cannot live in this package.
var (
	ToEnvelope   = toEnvelope
	ErrRoundTrip = errRoundTrip
)
