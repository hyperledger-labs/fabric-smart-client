/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tlsconfig

import (
	"net"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// ListenAddress returns <prefix>.address (prefix is "fsc.web" or "fsc.grpc"), or an error
// when it is empty or not host:port. An empty address would make net.Listen bind a random
// port on all interfaces, and a malformed one would only fail once the node starts serving.
func ListenAddress(c interface{ GetString(key string) string }, prefix string) (string, error) {
	addr := c.GetString(prefix + ".address")
	if addr == "" {
		return "", errors.Errorf("%s.enabled is true but %s.address is not set", prefix, prefix)
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return "", errors.Wrapf(err, "invalid %s.address [%s]", prefix, addr)
	}
	return addr, nil
}
