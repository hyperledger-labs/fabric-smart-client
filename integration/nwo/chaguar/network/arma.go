/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package network

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/arma"
	fabric_network "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
)

const (
	// ArmaAssemblerPortName and ArmaBatcherPortName are the ports of the two roles an
	// orderer has no port for. The router takes the orderer's Listen port, which is the
	// address OrdererEndpoints publishes for broadcast, and the consenter takes its
	// Cluster port, which is where the ConsenterMapping puts it.
	ArmaAssemblerPortName api.PortName = "ArmaAssembler"
	ArmaBatcherPortName   api.PortName = "ArmaBatcher"

	// armaSharedConfigFile is the name armageddon gives the binary it writes into the
	// output directory.
	armaSharedConfigFile = "shared_config.binpb"

	// armaParties is the number of parties the test node image runs: run_all.sh starts
	// party1 to party4.
	armaParties = 4
)

// ArmaDir holds the Arma ordering service's shared configuration, the binary generated
// from it, and the local configurations of its nodes under config.
func (n *Network) ArmaDir() string {
	return filepath.Join(n.Context.RootDir(), n.Prefix, "arma")
}

// ArmaConfigDir holds one directory party<i> per party with its nodes' local
// configurations, which the Arma container mounts at arma.ContainerConfigDir.
func (n *Network) ArmaConfigDir() string {
	return filepath.Join(n.ArmaDir(), "config")
}

// ArmaSharedConfigPath is the binary armageddon writes, which configtxgen puts in the
// config block as the consensus metadata every Arma node boots from.
func (n *Network) ArmaSharedConfigPath() string {
	return filepath.Join(n.ArmaDir(), armaSharedConfigFile)
}

// CheckArmaTopology fails unless the network has the four orderers, with ids 1 to 4,
// that stand in for the parties the test node image runs.
func (n *Network) CheckArmaTopology() {
	gomega.Expect(n.Orderers).To(gomega.HaveLen(armaParties),
		"an Arma network needs %d orderers, one per party run_all.sh starts", armaParties)
	for i, o := range n.Orderers {
		gomega.Expect(o.Id).To(gomega.Equal(i+1), "orderer [%s] must stand in for party %d", o.Name, i+1)
	}
}

// ReserveArmaPorts gives every party's assembler and batcher a port, on top of the
// ports the orderer already has. It runs after the orderers' own ports are reserved,
// because it adds to that map.
func (n *Network) ReserveArmaPorts() {
	for _, o := range n.Orderers {
		ports := n.Context.PortsByOrdererID(n.Prefix, o.ID())
		gomega.Expect(ports).NotTo(gomega.BeNil(), "expected orderer ports to be reserved [%s]", o.ID())

		for _, name := range []api.PortName{ArmaAssemblerPortName, ArmaBatcherPortName} {
			ports[name] = n.Context.ReservePort()
		}
		n.Context.SetPortsByOrdererID(n.Prefix, o.ID(), ports)
	}
}

// armaNodeOrderer is the orderer whose crypto the node of role r of the party o stands
// in for carries. The consenter has o's own, which its ConsenterMapping entry names;
// every other role has an identity of its own, which GenerateCryptoConfig adds, because
// Arma nodes may not share a signing key.
func armaNodeOrderer(o *topology.Orderer, r arma.Role) *topology.Orderer {
	if r == arma.RoleConsenter {
		return o
	}
	return &topology.Orderer{Name: o.Name + "-" + string(r), Organization: o.Organization, Id: o.Id}
}

// ArmaPorts are the ports of the party's nodes that clients reach from outside the
// container: the routers FSC nodes broadcast to and the assemblers the committers
// deliver from. Consenters and batchers are reached only inside the container.
func (n *Network) ArmaPorts() []int {
	var ports []int
	for _, o := range n.Orderers {
		ports = append(ports,
			int(n.OrdererPort(o, fabric_network.ListenPort)),
			int(n.OrdererPort(o, ArmaAssemblerPortName)))
	}
	return ports
}

func (n *Network) armaPort(o *topology.Orderer, r arma.Role) int {
	switch r {
	case arma.RoleRouter:
		return int(n.OrdererPort(o, fabric_network.ListenPort))
	case arma.RoleConsenter:
		return int(n.OrdererPort(o, fabric_network.ClusterPort))
	case arma.RoleAssembler:
		return int(n.OrdererPort(o, ArmaAssemblerPortName))
	default:
		return int(n.OrdererPort(o, ArmaBatcherPortName))
	}
}

// ArmaParties describes the network's orderers as Arma parties, orderer i standing in
// for party i: its consenter is the orderer itself, on the orderer's Cluster port, and
// its router, assembler and batcher sign with identities of their own, issued to
// <orderer>-router and so on by GenerateCryptoConfig.
func (n *Network) ArmaParties() []arma.Party {
	parties := make([]arma.Party, 0, len(n.Orderers))
	for _, o := range n.Orderers {
		org := n.Organization(o.Organization)
		gomega.Expect(org).NotTo(gomega.BeNil(), "no organization for orderer [%s]", o.Name)

		nodes := map[arma.Role]arma.Node{}
		for _, r := range arma.Roles() {
			id := armaNodeOrderer(o, r)
			nodes[r] = arma.Node{
				Port:     n.armaPort(o, r),
				MSPDir:   n.OrdererLocalMSPDir(id),
				SignCert: n.OrdererSignCert(id),
			}
		}
		parties = append(parties, arma.Party{
			ID:   o.Id,
			Host: n.OrdererHost(o),
			// Every party in one orderer organization lists that organization's
			// authorities. Arma requires a party's TLSCACerts to be exactly the TLS CA
			// set of the MSP its ConsenterMapping entry names, and all four entries
			// name the same MSP.
			CACerts:    []string{n.OrgOrdererCACertificatePath(org)},
			TLSCACerts: []string{n.OrgOrdererTLSCACertificatePath(org)},
			MSPID:      org.MSPID,
			TLSDir:     n.OrdererLocalTLSDir(o),
			Nodes:      nodes,
		})
	}
	return parties
}

// GenerateCryptoConfig writes the crypto config of the network. For a network that
// orders through Arma it adds, next to each orderer, the identities of the party's
// router, assembler and batcher, with the orderer's host names.
func (n *Network) GenerateCryptoConfig() {
	n.Network.GenerateCryptoConfig()
	if n.ArmaImage == "" {
		return
	}

	raw, err := os.ReadFile(n.CryptoConfigPath())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	var cfg map[string]any
	gomega.Expect(yaml.Unmarshal(raw, &cfg)).To(gomega.Succeed())

	orgs, _ := cfg["OrdererOrgs"].([]any)
	for _, rawOrg := range orgs {
		org, _ := rawOrg.(map[string]any)
		specs, _ := org["Specs"].([]any)
		var extra []any
		for _, rawSpec := range specs {
			spec, _ := rawSpec.(map[string]any)
			for _, r := range []arma.Role{arma.RoleRouter, arma.RoleAssembler, arma.RoleBatcher} {
				extra = append(extra, map[string]any{"Hostname": fmt.Sprintf("%s-%s", spec["Hostname"], r), "SANS": spec["SANS"]})
			}
		}
		org["Specs"] = append(specs, extra...)
	}

	raw, err = yaml.Marshal(cfg)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(os.WriteFile(n.CryptoConfigPath(), raw, 0o644)).To(gomega.Succeed())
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

	// armageddon ships in the orderer image rather than among the Chaguar tools, so it
	// runs in a container of its own. The configuration names the certificates by their
	// path on this machine, so the network's directory is mounted where it expects it,
	// and the container runs as this user, or what it writes there would belong to root
	// and the test could not clean up after itself.
	root := n.Context.RootDir()
	out, err := exec.Command("docker", "run", "--rm",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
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

// GenerateArmaLocalConfigs writes the local configuration of every node of every party
// under ArmaConfigDir. The paths in them are paths on this machine: the Arma container
// mounts the network's directory at the same path. Every node boots from the network's
// config block, the one the committers and the FSC nodes boot from.
func (n *Network) GenerateArmaLocalConfigs() {
	gomega.Expect(n.Channels).To(gomega.HaveLen(1), "an Arma network orders one channel")
	block := n.OutputBlockPath(n.Channels[0].Name)

	for _, p := range n.ArmaParties() {
		dir := filepath.Join(n.ArmaConfigDir(), "party"+strconv.Itoa(p.ID))
		gomega.Expect(os.MkdirAll(dir, 0o755)).To(gomega.Succeed())
		for _, r := range arma.Roles() {
			raw, err := arma.LocalConfigYAML(p, r, block)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(os.WriteFile(filepath.Join(dir, r.ConfigFile()), raw, 0o644)).To(gomega.Succeed())
		}
	}
}
