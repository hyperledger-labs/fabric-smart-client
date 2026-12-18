/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package arma builds the configuration an Arma ordering service boots from.
package arma

import (
	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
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

// A node presents ServerTLSCert to the clients that connect to it and ClientTLSCert
// when it connects to another node, which checks it against this entry. Both are the
// party's TLSCert.
type endpoint struct {
	Host          string `yaml:"Host"`
	Port          int    `yaml:"Port"`
	SignCert      string `yaml:"SignCert"`
	ServerTLSCert string `yaml:"ServerTLSCert"`
	ClientTLSCert string `yaml:"ClientTLSCert"`
}

type batcher struct {
	ShardID  int `yaml:"ShardID"`
	endpoint `yaml:",inline"`
}

// The role keys are the ones the orderer's own types declare, not the ones the sample
// configuration in the image shows: the sample still carries the names from before the
// shared configuration changed shape, and a name the orderer does not know reads as an
// empty value rather than as an error.
type party struct {
	PartyID    int       `yaml:"PartyID"`
	CACerts    []string  `yaml:"CACerts"`
	TLSCACerts []string  `yaml:"TLSCACerts"`
	Consenter  endpoint  `yaml:"ConsenterConfig"`
	Router     endpoint  `yaml:"RouterConfig"`
	Assembler  endpoint  `yaml:"AssemblerConfig"`
	Batchers   []batcher `yaml:"BatchersConfig"`
}

type smartBFT struct {
	RequestBatchMaxInterval   string `yaml:"RequestBatchMaxInterval"`
	RequestForwardTimeout     string `yaml:"RequestForwardTimeout"`
	RequestComplainTimeout    string `yaml:"RequestComplainTimeout"`
	RequestAutoRemoveTimeout  string `yaml:"RequestAutoRemoveTimeout"`
	ViewChangeResendInterval  string `yaml:"ViewChangeResendInterval"`
	ViewChangeTimeout         string `yaml:"ViewChangeTimeout"`
	LeaderHeartbeatTimeout    string `yaml:"LeaderHeartbeatTimeout"`
	CollectTimeout            string `yaml:"CollectTimeout"`
	IncomingMessageBufferSize int    `yaml:"IncomingMessageBufferSize"`
	RequestPoolSize           int    `yaml:"RequestPoolSize"`
	LeaderHeartbeatCount      int    `yaml:"LeaderHeartbeatCount"`
}

type consensus struct {
	SmartBFT smartBFT `yaml:"SmartBFT"`
}

type batchTimeouts struct {
	BatchCreationTimeout  string `yaml:"BatchCreationTimeout"`
	FirstStrikeThreshold  string `yaml:"FirstStrikeThreshold"`
	SecondStrikeThreshold string `yaml:"SecondStrikeThreshold"`
	AutoRemoveTimeout     string `yaml:"AutoRemoveTimeout"`
}

type batchSize struct {
	MaxMessageCount   int `yaml:"MaxMessageCount"`
	AbsoluteMaxBytes  int `yaml:"AbsoluteMaxBytes"`
	PreferredMaxBytes int `yaml:"PreferredMaxBytes"`
}

type batching struct {
	BatchTimeouts   batchTimeouts `yaml:"BatchTimeouts"`
	BatchSize       batchSize     `yaml:"BatchSize"`
	RequestMaxBytes int           `yaml:"RequestMaxBytes"`
}

type sharedConfig struct {
	Parties    []party   `yaml:"Parties"`
	Consensus  consensus `yaml:"Consensus"`
	Batching   batching  `yaml:"Batching"`
	MaxPartyID int       `yaml:"MaxPartyID"`
}

// The consensus and batching parameters of the release's own sample configuration.
//
// They are spelled out rather than left to the orderer, which applies no defaults when
// it loads the configuration: a field left out arrives as zero, and a zero batch
// timeout or request size is rejected when a node validates the bootstrap block. The
// sample writes PreferredMaxBytes as "2 MB", which is not a number the orderer can
// read, so it is written here as the byte count it means.
func defaultConsensus() consensus {
	return consensus{SmartBFT: smartBFT{
		RequestBatchMaxInterval:   "200ms",
		RequestForwardTimeout:     "5s",
		RequestComplainTimeout:    "20s",
		RequestAutoRemoveTimeout:  "3m0s",
		ViewChangeResendInterval:  "5s",
		ViewChangeTimeout:         "20s",
		LeaderHeartbeatTimeout:    "1m0s",
		CollectTimeout:            "1s",
		IncomingMessageBufferSize: 200,
		RequestPoolSize:           100000,
		LeaderHeartbeatCount:      10,
	}}
}

func defaultBatching() batching {
	return batching{
		BatchTimeouts: batchTimeouts{
			BatchCreationTimeout:  "500ms",
			FirstStrikeThreshold:  "10s",
			SecondStrikeThreshold: "10s",
			AutoRemoveTimeout:     "10s",
		},
		BatchSize: batchSize{
			MaxMessageCount:   10000,
			AbsoluteMaxBytes:  10485760,
			PreferredMaxBytes: 2 * 1024 * 1024,
		},
		RequestMaxBytes: 1048576,
	}
}

// SharedConfigYAML renders the shared configuration of parties, the file armageddon
// createSharedConfigProto turns into the binary that configtxgen puts in the config
// block.
func SharedConfigYAML(parties []Party) ([]byte, error) {
	if len(parties) == 0 {
		return nil, errors.New("an Arma network needs at least one party")
	}

	cfg := sharedConfig{
		Parties:    make([]party, 0, len(parties)),
		Consensus:  defaultConsensus(),
		Batching:   defaultBatching(),
		MaxPartyID: len(parties),
	}
	for _, p := range parties {
		if p.ID < 1 {
			return nil, errors.Errorf("party ids count from one, got %d", p.ID)
		}
		at := func(port int) endpoint {
			return endpoint{
				Host: p.Host, Port: port, SignCert: p.SignCert,
				ServerTLSCert: p.TLSCert, ClientTLSCert: p.TLSCert,
			}
		}
		cfg.Parties = append(cfg.Parties, party{
			PartyID:    p.ID,
			CACerts:    p.CACerts,
			TLSCACerts: p.TLSCACerts,
			Consenter:  at(p.ConsenterPort),
			Router:     at(p.RouterPort),
			Assembler:  at(p.AssemblerPort),
			Batchers:   []batcher{{ShardID: shardID, endpoint: at(p.BatcherPort)}},
		})
	}

	return yaml.Marshal(cfg)
}
