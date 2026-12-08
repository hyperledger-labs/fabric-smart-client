/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"fmt"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/network"
)

// consenter is one identity the mock ordering service signs blocks as. The
// fabric-x committer container binds a single ordering endpoint, so the BFT
// client's 3f+1 consenters are distinguished by their MSP identity alone.
type consenter struct {
	MSPID  string
	MSPDir string
}

// ordererConsenters resolves one consenter identity per orderer in the topology.
func ordererConsenters(n *network.Network) []consenter {
	consenters := make([]consenter, 0, len(n.Orderers))
	for _, o := range n.Orderers {
		consenters = append(consenters, consenter{
			MSPID:  n.Organization(o.Organization).MSPID,
			MSPDir: containerOrdererMSPDir(n, o),
		})
	}

	return consenters
}

// ordererYAML returns the mock orderer's configuration that is not a scalar: one entry of
// consenter-msp-identities per orderer of the topology. An SC_ORDERER_* variable sets at most
// one item of a list, so nwo passes it in SC_ORDERER_YAML, which replaces the image's
// mock-orderer.yaml; every other setting comes from the SC_ORDERER_* variables of
// containerEnvVars.
func ordererYAML(consenters []consenter) string {
	var b strings.Builder
	b.WriteString("consenter-msp-identities:\n")
	for _, c := range consenters {
		fmt.Fprintf(&b, "  - msp-id: %s\n    msp-dir: %s\n", c.MSPID, c.MSPDir)
	}

	return b.String()
}
