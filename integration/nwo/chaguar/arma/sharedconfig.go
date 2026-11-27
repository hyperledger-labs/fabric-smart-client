/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package arma builds the configuration an Arma ordering service boots from.
package arma

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// shardID is the shard every batcher serves. run_all.sh in the test node image starts
// one batcher per party, from local_config_batcher1.yaml, so there is a single shard.
const shardID = 1

// Party is one Arma party: a router, a consenter, an assembler and a batcher, all four
// reached at Host on a port of their own.
//
// The four roles share the party's identity, which is the identity of the orderer
// standing in for it. Arma accepts that: it asks only that each role's signing
// certificate chain to the party's CACerts and its TLS certificate to the party's
// TLSCACerts, and that a node's own certificates equal its entry here. One behaviour
// follows from sharing, and is harmless for a test network: a consenter authorizes its
// own party's router, assembler and batcher by exact TLS certificate match, so with a
// shared certificate it cannot tell the three apart.
type Party struct {
	// ID is the party's number, counting from one.
	ID int
	// Host is the name every role of the party is reached at. It must be a name the
	// party's TLS certificate carries, because the other parties verify it.
	Host string
	// CACerts and TLSCACerts are the certificate authorities the party's signing and
	// TLS certificates chain to. TLSCACerts must be exactly the TLS CA set of the MSP
	// the party's ConsenterMapping entry names, so parties in one organization list
	// the same authority.
	CACerts    []string
	TLSCACerts []string
	// SignCert and TLSCert are the party's identity, shared by its four roles.
	SignCert string
	TLSCert  string
	// RouterPort, ConsenterPort, AssemblerPort and BatcherPort are where each role
	// listens. ConsenterPort must match the port of the party's ConsenterMapping entry
	// in the config block, which every Arma node checks when it validates the
	// bootstrap block at startup.
	RouterPort    int
	ConsenterPort int
	AssemblerPort int
	BatcherPort   int
}

type endpoint struct {
	Host     string `yaml:"Host"`
	Port     int    `yaml:"Port"`
	SignCert string `yaml:"SignCert"`
	TLSCert  string `yaml:"TLSCert"`
}

type batcher struct {
	ShardID  int    `yaml:"ShardID"`
	Host     string `yaml:"Host"`
	Port     int    `yaml:"Port"`
	SignCert string `yaml:"SignCert"`
	TLSCert  string `yaml:"TLSCert"`
}

type party struct {
	PartyID    int       `yaml:"PartyID"`
	CACerts    []string  `yaml:"CACerts"`
	TLSCACerts []string  `yaml:"TLSCACerts"`
	Consenter  endpoint  `yaml:"Consenter"`
	Router     endpoint  `yaml:"Router"`
	Assembler  endpoint  `yaml:"Assembler"`
	Batchers   []batcher `yaml:"Batchers"`
}

type sharedConfig struct {
	Parties  []party  `yaml:"Parties"`
	Batching batching `yaml:"Batching"`
}

type batching struct {
	MaxPartyID int `yaml:"MaxPartyID"`
}

// SharedConfigYAML renders the shared configuration of parties, the file armageddon
// createSharedConfigProto turns into the binary that configtxgen puts in the config
// block. Everything it leaves out keeps the defaults of the Arma release in use, so a
// new tunable does not have to be mirrored here to pick up its default.
func SharedConfigYAML(parties []Party) ([]byte, error) {
	if len(parties) == 0 {
		return nil, fmt.Errorf("an Arma network needs at least one party")
	}

	cfg := sharedConfig{
		Parties:  make([]party, 0, len(parties)),
		Batching: batching{MaxPartyID: len(parties)},
	}
	for _, p := range parties {
		if p.ID < 1 {
			return nil, fmt.Errorf("party ids count from one, got %d", p.ID)
		}
		at := func(port int) endpoint {
			return endpoint{Host: p.Host, Port: port, SignCert: p.SignCert, TLSCert: p.TLSCert}
		}
		cfg.Parties = append(cfg.Parties, party{
			PartyID:    p.ID,
			CACerts:    p.CACerts,
			TLSCACerts: p.TLSCACerts,
			Consenter:  at(p.ConsenterPort),
			Router:     at(p.RouterPort),
			Assembler:  at(p.AssemblerPort),
			Batchers: []batcher{{
				ShardID: shardID, Host: p.Host, Port: p.BatcherPort,
				SignCert: p.SignCert, TLSCert: p.TLSCert,
			}},
		})
	}

	return yaml.Marshal(cfg)
}
