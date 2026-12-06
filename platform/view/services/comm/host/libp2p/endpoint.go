/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package libp2p

import (
	"fmt"
	"net"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
)

// addressToEndpoint converts a host:port address into a libp2p TCP multiaddress, resolving the
// host to its first IP address, or keeping it as is when it does not resolve.
func addressToEndpoint(endpoint string) (string, error) {
	s := strings.Split(endpoint, ":")
	if len(s) > 2 {
		if host := strings.Join(s[:len(s)-1], ":"); host == "[::1]" {
			s = []string{"0.0.0.0", s[len(s)-1]}
		}
	}
	if len(s) != 2 {
		return "", errors.Errorf("invalid endpoint [%s], expected 2 components, got [%d]", endpoint, len(s))
	}
	var addrS string
	addr, err := net.LookupIP(s[0])
	if err != nil {
		addrS = s[0]
	} else {
		addrS = addr[0].String()
	}
	port := s[1]

	return fmt.Sprintf("/ip4/%s/tcp/%s", addrS, port), nil
}
