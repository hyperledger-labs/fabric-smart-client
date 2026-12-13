/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package viewservice

import (
	"regexp"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// protocolName is the form of a protocol name.
var protocolName = regexp.MustCompile(`^[a-z0-9-]+/[a-z0-9-]+$`)

// IsProtocolName reports whether p has the form "<component>/<name>" of a protocol name, both
// parts matching [a-z0-9-]+.
func IsProtocolName(p string) bool {
	return protocolName.MatchString(p)
}

// ProtocolOf returns the protocol name "<component>/<name>" v declares, or "" if it declares
// none or an invalid one.
func ProtocolOf(v view.View) string {
	pv, ok := v.(view.ProtocolView)
	if !ok {
		return ""
	}
	component, name := pv.Protocol()
	if p := component + "/" + name; IsProtocolName(p) {
		return p
	}
	logger.Warnf("view [%s] declares an invalid protocol name [%s/%s], ignoring it", view.GetIdentifier(v), component, name)
	return ""
}
