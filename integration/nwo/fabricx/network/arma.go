/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	fabric_network "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabricx/arma"
)

const (
	// ArmaRouterPortName, ArmaAssemblerPortName and ArmaBatcherPortName are the ports
	// of a party's three other roles. The consenter has no name of its own because it
	// listens on the orderer's Listen port: every Arma node validates the bootstrap
	// block when it starts, and that check requires the party's ConsenterMapping
	// entry, which carries that port, to match the party's consenter in the shared
	// configuration.
	ArmaRouterPortName    api.PortName = "ArmaRouter"
	ArmaAssemblerPortName api.PortName = "ArmaAssembler"
	ArmaBatcherPortName   api.PortName = "ArmaBatcher"

	// armaSharedConfigFile is the name armageddon gives the binary it writes into the
	// output directory.
	armaSharedConfigFile = "shared_config.bin"
)

// armaPortNames are the ports reserved for every party on top of the orderer's own.
func armaPortNames() []api.PortName {
	return []api.PortName{ArmaRouterPortName, ArmaAssemblerPortName, ArmaBatcherPortName}
}

// ArmaDir holds the Arma ordering service's shared configuration and the binary
// generated from it.
func (n *Network) ArmaDir() string {
	return filepath.Join(n.Context.RootDir(), n.Prefix, "arma")
}

// ArmaSharedConfigPath is the binary armageddon writes, which configtxgen puts in the
// config block as the consensus metadata every Arma node boots from.
func (n *Network) ArmaSharedConfigPath() string {
	return filepath.Join(n.ArmaDir(), armaSharedConfigFile)
}

// ReserveArmaPorts gives every party's router, assembler and batcher a port, on top of
// the ports the orderer already has. It runs after the orderers' own ports are
// reserved, because it adds to that map.
func (n *Network) ReserveArmaPorts() {
	for _, o := range n.Orderers {
		ports := n.Context.PortsByOrdererID(n.Prefix, o.ID())
		gomega.Expect(ports).NotTo(gomega.BeNil(), "expected orderer ports to be reserved [%s]", o.ID())

		for _, name := range armaPortNames() {
			ports[name] = n.Context.ReservePort()
		}
		n.Context.SetPortsByOrdererID(n.Prefix, o.ID(), ports)
	}
}

// ArmaParties describes the network's orderers as Arma parties, orderer i standing in
// for party i. A party's four roles share that orderer's identity, which is all Arma
// asks for: see arma.Party.
func (n *Network) ArmaParties() []arma.Party {
	parties := make([]arma.Party, 0, len(n.Orderers))
	for _, o := range n.Orderers {
		org := n.Organization(o.Organization)
		gomega.Expect(org).NotTo(gomega.BeNil(), "no organization for orderer [%s]", o.Name)

		parties = append(parties, arma.Party{
			ID:   o.Id,
			Host: n.OrdererHost(o),
			// Every party in one orderer organization lists that organization's
			// authorities. Arma requires a party's TLSCACerts to be exactly the TLS CA
			// set of the MSP its ConsenterMapping entry names, and all four entries
			// name the same MSP.
			CACerts:       []string{n.OrgOrdererCACertificatePath(org)},
			TLSCACerts:    []string{n.OrgOrdererTLSCACertificatePath(org)},
			SignCert:      n.OrdererSignCert(o),
			TLSCert:       filepath.Join(n.OrdererLocalTLSDir(o), "server.crt"),
			ConsenterPort: int(n.OrdererPort(o, fabric_network.ListenPort)),
			RouterPort:    int(n.OrdererPort(o, ArmaRouterPortName)),
			AssemblerPort: int(n.OrdererPort(o, ArmaAssemblerPortName)),
			BatcherPort:   int(n.OrdererPort(o, ArmaBatcherPortName)),
		})
	}
	return parties
}

// GenerateArmaSharedConfig writes the shared configuration of the network's parties and
// turns it into the binary the config block carries.
//
// It runs after cryptogen and before the channel blocks are created: armageddon reads
// the certificates the configuration points at, and configtxgen reads the binary.
func (n *Network) GenerateArmaSharedConfig() {
	gomega.Expect(os.MkdirAll(n.ArmaDir(), 0o755)).To(gomega.Succeed())

	raw, err := arma.SharedConfigYAML(n.ArmaParties())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	yamlPath := filepath.Join(n.ArmaDir(), "shared_config.yaml")
	gomega.Expect(os.WriteFile(yamlPath, raw, 0o644)).To(gomega.Succeed())

	// armageddon lives in the orderer image rather than among the fabric-x tools, so it
	// runs in a container of its own. The configuration names the certificates by their
	// path on this machine, so the network's directory is mounted where it expects it.
	root := n.Context.RootDir()
	out, err := exec.Command("docker", "run", "--rm",
		"-v", root+":"+root,
		"--entrypoint", "armageddon",
		n.ArmaImage,
		"createSharedConfigProto",
		"--sharedConfigYaml="+yamlPath,
		"--output="+n.ArmaDir(),
	).CombinedOutput()
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), "armageddon createSharedConfigProto failed:\n%s", out)
	gomega.Expect(n.ArmaSharedConfigPath()).To(gomega.BeAnExistingFile(),
		"armageddon wrote no shared configuration:\n%s", out)
}
