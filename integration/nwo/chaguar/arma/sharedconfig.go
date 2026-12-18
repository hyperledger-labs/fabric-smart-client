/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Package arma builds the configuration an Arma ordering service boots from.
package arma

import (
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

// shardID is the shard every batcher serves. run_all.sh in the test node image starts
// one batcher per party, from local_config_batcher1.yaml, so there is a single shard.
const shardID = 1

// AbsoluteMaxBytes is the largest batch, in bytes. Every Arma node checks at startup
// that it equals the BatchSize.AbsoluteMaxBytes of the config block's orderer section,
// which nwo's configtx template sets to 98 MB unless the profile sets Blocks.
const AbsoluteMaxBytes = 98 * 1024 * 1024

// Party is one Arma party: a router, a consenter, an assembler and a batcher, all
// reached at Host on a port of their own.
//
// Each node signs with an identity of its own, because every Arma node rejects a
// bootstrap block in which two nodes share a signing key. The four nodes share the
// party's TLS certificate, as their server and as their client certificate.
type Party struct {
	// ID is the party's number, counting from one.
	ID int
	// Host is the name every node of the party is reached at. It must be a name the
	// party's TLS certificate carries, because the other nodes and the clients verify
	// it.
	Host string
	// CACerts and TLSCACerts are the certificate authorities the nodes' signing and
	// TLS certificates chain to. TLSCACerts must be exactly the TLS CA set of the MSP
	// the party's ConsenterMapping entry names, so parties in one organization list
	// the same authority.
	CACerts    []string
	TLSCACerts []string
	// MSPID is the MSP every node of the party signs as, the one its ConsenterMapping
	// entry names.
	MSPID string
	// TLSDir holds the party's server.crt and server.key, which all four nodes use.
	TLSDir string
	// Nodes holds one entry for each of the four roles.
	Nodes map[Role]Node
}

// Node is one role of a party.
type Node struct {
	// Port is where the node listens. The consenter's must match the port of the
	// party's ConsenterMapping entry in the config block.
	Port int
	// MSPDir is the node's local MSP, and SignCert its signing certificate in it. The
	// consenter's must be the Identity of the party's ConsenterMapping entry.
	MSPDir   string
	SignCert string
}

// TLSCert is the certificate every node of the party presents.
func (p Party) TLSCert() string { return filepath.Join(p.TLSDir, "server.crt") }

// A node presents ServerTLSCert to the clients that connect to it and ClientTLSCert
// when it connects to another node, which checks it against this entry.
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
// configuration in the image shows: a name the orderer does not know reads as an empty
// value rather than as an error.
type party struct {
	PartyID    int       `yaml:"PartyID"`
	CACerts    []string  `yaml:"CACerts"`
	TLSCACerts []string  `yaml:"TLSCACerts"`
	Consenter  endpoint  `yaml:"ConsenterConfig"`
	Router     endpoint  `yaml:"RouterConfig"`
	Assembler  endpoint  `yaml:"AssemblerConfig"`
	Batchers   []batcher `yaml:"BatchersConfig"`
}

// smartBFT has lowercase keys: the orderer decodes this section into SmartBFT's own
// Configuration, which declares no yaml tags, so only the lowercased field names match
// and any other key is dropped without an error.
type smartBFT struct {
	RequestBatchMaxCount          int    `yaml:"requestbatchmaxcount"`
	RequestBatchMaxBytes          int    `yaml:"requestbatchmaxbytes"`
	RequestBatchMaxInterval       string `yaml:"requestbatchmaxinterval"`
	IncomingMessageBufferSize     int    `yaml:"incomingmessagebuffersize"`
	RequestPoolSize               int    `yaml:"requestpoolsize"`
	RequestForwardTimeout         string `yaml:"requestforwardtimeout"`
	RequestComplainTimeout        string `yaml:"requestcomplaintimeout"`
	RequestAutoRemoveTimeout      string `yaml:"requestautoremovetimeout"`
	ViewChangeResendInterval      string `yaml:"viewchangeresendinterval"`
	ViewChangeTimeout             string `yaml:"viewchangetimeout"`
	LeaderHeartbeatTimeout        string `yaml:"leaderheartbeattimeout"`
	LeaderHeartbeatCount          int    `yaml:"leaderheartbeatcount"`
	NumOfTicksBehindBeforeSyncing int    `yaml:"numofticksbehindbeforesyncing"`
	CollectTimeout                string `yaml:"collecttimeout"`
	SyncOnStart                   bool   `yaml:"synconstart"`
	SpeedUpViewChange             bool   `yaml:"speedupviewchange"`
	LeaderRotation                bool   `yaml:"leaderrotation"`
	DecisionsPerLeader            int    `yaml:"decisionsperleader"`
	RequestMaxBytes               int    `yaml:"requestmaxbytes"`
	RequestPoolSubmitTimeout      string `yaml:"requestpoolsubmittimeout"`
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

// requestMaxBytes is the largest request. SmartBFT's limit must be at least the
// batching one, or a node rejects the bootstrap block.
const requestMaxBytes = 1024 * 1024

// The consensus and batching parameters are written in full: the orderer applies no
// defaults to the shared configuration, and a node rejects a bootstrap block with a
// zero value. They follow the configuration armageddon generates for the release, with
// two changes. requestmaxbytes is at least the batching limit, and synconstart is on,
// so that a consenter that restarts catches up with the others at once rather than
// after it has fallen numofticksbehindbeforesyncing heartbeats behind.
func defaultConsensus() consensus {
	return consensus{SmartBFT: smartBFT{
		RequestBatchMaxCount:          100,
		RequestBatchMaxBytes:          10 * 1024 * 1024,
		RequestBatchMaxInterval:       "500ms",
		IncomingMessageBufferSize:     10000,
		RequestPoolSize:               50000,
		RequestForwardTimeout:         "10s",
		RequestComplainTimeout:        "20s",
		RequestAutoRemoveTimeout:      "3m0s",
		ViewChangeResendInterval:      "5s",
		ViewChangeTimeout:             "20s",
		LeaderHeartbeatTimeout:        "1m0s",
		LeaderHeartbeatCount:          10,
		NumOfTicksBehindBeforeSyncing: 10,
		CollectTimeout:                "1s",
		SyncOnStart:                   true,
		RequestMaxBytes:               requestMaxBytes,
		RequestPoolSubmitTimeout:      "5s",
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
			AbsoluteMaxBytes:  AbsoluteMaxBytes,
			PreferredMaxBytes: 2 * 1024 * 1024,
		},
		RequestMaxBytes: requestMaxBytes,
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
		at := func(r Role) endpoint {
			n := p.Nodes[r]
			return endpoint{
				Host: p.Host, Port: n.Port, SignCert: n.SignCert,
				ServerTLSCert: p.TLSCert(), ClientTLSCert: p.TLSCert(),
			}
		}
		for _, r := range Roles() {
			if _, ok := p.Nodes[r]; !ok {
				return nil, errors.Errorf("party %d has no %s", p.ID, r)
			}
		}
		cfg.Parties = append(cfg.Parties, party{
			PartyID:    p.ID,
			CACerts:    p.CACerts,
			TLSCACerts: p.TLSCACerts,
			Consenter:  at(RoleConsenter),
			Router:     at(RoleRouter),
			Assembler:  at(RoleAssembler),
			Batchers:   []batcher{{ShardID: shardID, endpoint: at(RoleBatcher)}},
		})
	}

	return yaml.Marshal(cfg)
}
