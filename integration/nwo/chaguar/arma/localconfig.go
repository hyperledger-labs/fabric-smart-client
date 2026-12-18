/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package arma

import (
	"fmt"
	"path"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// ContainerConfigDir is where the test node image looks for the local configurations,
// one directory party<i> per party. When it finds them it starts the nodes from them
// rather than generating a network of its own.
const ContainerConfigDir = "/tmp/arma-all-in-one/config"

// Role is one of the four processes a party runs.
type Role string

const (
	RoleRouter    Role = "router"
	RoleBatcher   Role = "batcher"
	RoleConsenter Role = "consenter"
	RoleAssembler Role = "assembler"
)

// Roles are the four roles, in the order run_all.sh starts them: a role waits for the
// one before it to answer its health endpoint.
func Roles() []Role {
	return []Role{RoleConsenter, RoleBatcher, RoleAssembler, RoleRouter}
}

// Command is the arma subcommand that runs the role. It is not always the role's name:
// the consenter runs under consensus.
func (r Role) Command() string {
	if r == RoleConsenter {
		return "consensus"
	}
	return string(r)
}

// ConfigFile is the name of the role's local configuration, the file run_all.sh passes
// to its process. The batcher's carries the number of the only shard it serves.
func (r Role) ConfigFile() string {
	if r == RoleBatcher {
		return "local_config_batcher1.yaml"
	}
	return "local_config_" + string(r) + ".yaml"
}

// CommandLine is the command line run_all.sh starts the role of party with, the same
// one a restarted node must run so that it can be found again.
func CommandLine(party int, r Role) string {
	return fmt.Sprintf("arma %s --config=%s", r.Command(), path.Join(ContainerConfigDir, "party"+strconv.Itoa(party), r.ConfigFile()))
}

// OperationsPort is the port of the health endpoint of the node listening on
// listenPort. The port is used inside the container only: run_all.sh waits on it.
func OperationsPort(listenPort int) int { return listenPort + 10000 }

type tlsConfig struct {
	Enabled            bool   `yaml:"Enabled"`
	PrivateKey         string `yaml:"PrivateKey"`
	Certificate        string `yaml:"Certificate"`
	ClientAuthRequired bool   `yaml:"ClientAuthRequired"`
}

type bootstrap struct {
	Method string `yaml:"Method"`
	File   string `yaml:"File"`
}

type general struct {
	ListenAddress string    `yaml:"ListenAddress"`
	ListenPort    int       `yaml:"ListenPort"`
	TLS           tlsConfig `yaml:"TLS"`
	Bootstrap     bootstrap `yaml:"Bootstrap"`
	LocalMSPDir   string    `yaml:"LocalMSPDir"`
	LocalMSPID    string    `yaml:"LocalMSPID"`
}

type fileStore struct {
	Location string `yaml:"Location"`
}

type batcherSection struct {
	ShardID int `yaml:"ShardID"`
}

type operations struct {
	ListenAddress string `yaml:"ListenAddress"`
	ListenPort    int    `yaml:"ListenPort"`
}

// The role sections tell the orderer which role a file configures, so each role sets
// its own, empty except for the batcher's shard.
type localConfig struct {
	PartyID    int             `yaml:"PartyID"`
	General    general         `yaml:"General"`
	FileStore  fileStore       `yaml:"FileStore"`
	Router     *struct{}       `yaml:"Router,omitempty"`
	Batcher    *batcherSection `yaml:"Batcher,omitempty"`
	Consensus  *struct{}       `yaml:"Consensus,omitempty"`
	Assembler  *struct{}       `yaml:"Assembler,omitempty"`
	Operations operations      `yaml:"Operations"`
}

// LocalConfigYAML renders the configuration the node of party p with role r reads when
// it starts, booting from bootstrapBlock.
//
// It sets only what nwo decides; the orderer applies its own defaults to the rest. nwo
// decides the port, which has to agree with the shared configuration, the identity,
// which is the node's own from nwo's crypto, and the block the node bootstraps from,
// the config block the committers and the FSC nodes also boot from. A node presents the
// party's TLS certificate as its server and, through the orderer's default, as its
// client certificate.
func LocalConfigYAML(p Party, r Role, bootstrapBlock string) ([]byte, error) {
	if p.ID < 1 {
		return nil, errors.Errorf("party ids count from one, got %d", p.ID)
	}
	n, ok := p.Nodes[r]
	if !ok {
		return nil, errors.Errorf("party %d has no %s", p.ID, r)
	}

	cfg := localConfig{
		PartyID: p.ID,
		General: general{
			ListenAddress: "0.0.0.0",
			ListenPort:    n.Port,
			TLS: tlsConfig{
				Enabled:     true,
				PrivateKey:  path.Join(p.TLSDir, "server.key"),
				Certificate: p.TLSCert(),
				// FSC nodes and committers connect to routers and assemblers; the
				// release's own configuration asks them for a client certificate.
				ClientAuthRequired: r == RoleRouter || r == RoleAssembler,
			},
			Bootstrap:   bootstrap{Method: "block", File: bootstrapBlock},
			LocalMSPDir: n.MSPDir,
			LocalMSPID:  p.MSPID,
		},
		// The store lives in the container, so a node that is stopped and started
		// again resumes from its ledger.
		FileStore:  fileStore{Location: path.Join("/storage", "party"+strconv.Itoa(p.ID), string(r))},
		Operations: operations{ListenAddress: "0.0.0.0", ListenPort: OperationsPort(n.Port)},
	}

	switch r {
	case RoleRouter:
		cfg.Router = &struct{}{}
	case RoleBatcher:
		cfg.Batcher = &batcherSection{ShardID: shardID}
	case RoleConsenter:
		cfg.Consensus = &struct{}{}
	case RoleAssembler:
		cfg.Assembler = &struct{}{}
	default:
		return nil, errors.Errorf("unknown Arma role [%s]", r)
	}

	return yaml.Marshal(cfg)
}
