/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package scv2

import (
	"fmt"
	"os"
	"strings"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabricx/network"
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

// generateMockOrdererConfigFile writes the part of the mock orderer's configuration that its
// environment cannot carry; every other setting comes from SC_ORDERER_* variables (see
// containerEnvVars). The file replaces the image's own mock-orderer.yaml, for two reasons:
//   - consenter-msp-identities lists one consenter per orderer of the topology. An
//     SC_ORDERER_* variable sets at most one item of a list, and nwo's orderers share one
//     organization, so the orderer cannot find them under an artifacts path either: it takes
//     one consenter per organization from there.
//   - artifacts-path must be empty, since a non-empty one overrides both genesis-block-path
//     and consenter-msp-identities. The image's file sets it, and the orderer ignores an
//     empty SC_ORDERER_ARTIFACTS_PATH.
func generateMockOrdererConfigFile(configPath string, consenters []consenter) error {
	var configContent strings.Builder
	configContent.WriteString("artifacts-path: \"\"\nconsenter-msp-identities:\n")
	for _, c := range consenters {
		fmt.Fprintf(&configContent, "  - msp-id: %s\n    msp-dir: %s\n", c.MSPID, c.MSPDir)
	}

	return os.WriteFile(configPath, []byte(configContent.String()), 0o600)
}
