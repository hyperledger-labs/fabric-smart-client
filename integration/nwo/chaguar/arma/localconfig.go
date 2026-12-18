/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package arma

import (
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
)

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

// Node is one role of one party, as that process reads itself. Every path is a path
// inside the container.
type Node struct {
	PartyID int
	Role    Role
	// MSPID and MSPDir are the identity the node signs with.
	MSPID  string
	MSPDir string
	// TLSDir holds the node's server.key, server.crt and ca.crt.
	TLSDir string
	// BootstrapBlock is the block the node starts from. It is the config block nwo
	// builds, the same one the committers and the FSC nodes boot from, which is what
	// puts them all on one set of organizations, policies and certificate authorities.
	BootstrapBlock string
	// StorageDir is where the node keeps its ledger.
	StorageDir string
	// ListenPort is where the node serves, and OperationsPort where it answers the
	// health check run_all.sh waits on. Only ListenPort is published on the host: the
	// health check runs inside the container.
	ListenPort     int
	OperationsPort int
}

type tlsConfig struct {
	Enabled            bool     `yaml:"Enabled"`
	PrivateKey         string   `yaml:"PrivateKey,omitempty"`
	Certificate        string   `yaml:"Certificate,omitempty"`
	RootCAs            []string `yaml:"RootCAs,omitempty"`
	ClientAuthRequired bool     `yaml:"ClientAuthRequired"`
}

type keepalive struct {
	ClientInterval    string `yaml:"ClientInterval"`
	ClientTimeout     string `yaml:"ClientTimeout"`
	ServerInterval    string `yaml:"ServerInterval"`
	ServerTimeout     string `yaml:"ServerTimeout"`
	ServerMinInterval string `yaml:"ServerMinInterval"`
}

type backoff struct {
	BaseDelay  string  `yaml:"BaseDelay"`
	Multiplier float64 `yaml:"Multiplier"`
	MaxDelay   string  `yaml:"MaxDelay"`
}

type bootstrap struct {
	Method string `yaml:"Method"`
	File   string `yaml:"File"`
}

// cluster is the client side of a node's connections to other nodes. Every role sets
// the client certificate, which each node checks at startup against its own
// ClientTLSCert in the shared configuration; only the consenter sets the rest.
type cluster struct {
	SendBufferSize                 int    `yaml:"SendBufferSize,omitempty"`
	ClientCertificate              string `yaml:"ClientCertificate"`
	ClientPrivateKey               string `yaml:"ClientPrivateKey"`
	RPCTimeout                     string `yaml:"RPCTimeout,omitempty"`
	ReplicationBufferSize          int    `yaml:"ReplicationBufferSize,omitempty"`
	ReplicationMaxRetryInterval    string `yaml:"ReplicationMaxRetryInterval,omitempty"`
	ReplicationMinRetryInterval    string `yaml:"ReplicationMinRetryInterval,omitempty"`
	ReplicationMaxRetryDuration    string `yaml:"ReplicationMaxRetryDuration,omitempty"`
	CertExpirationWarningThreshold string `yaml:"CertExpirationWarningThreshold,omitempty"`
}

type bccspSW struct {
	Security int    `yaml:"Security"`
	Hash     string `yaml:"Hash"`
}

type bccsp struct {
	Default string  `yaml:"Default"`
	SW      bccspSW `yaml:"SW"`
}

type general struct {
	ListenAddress  string    `yaml:"ListenAddress"`
	ListenPort     int       `yaml:"ListenPort"`
	TLS            tlsConfig `yaml:"TLS"`
	Keepalive      keepalive `yaml:"Keepalive"`
	Backoff        backoff   `yaml:"Backoff"`
	MaxRecvMsgSize int       `yaml:"MaxRecvMsgSize"`
	MaxSendMsgSize int       `yaml:"MaxSendMsgSize"`
	Bootstrap      bootstrap `yaml:"Bootstrap"`
	Cluster        cluster   `yaml:"Cluster"`
	LocalMSPDir    string    `yaml:"LocalMSPDir"`
	LocalMSPID     string    `yaml:"LocalMSPID"`
	BCCSP          bccsp     `yaml:"BCCSP"`
	LogSpec        string    `yaml:"LogSpec"`
}

type fileStore struct {
	Location string `yaml:"Location"`
}

type throttling struct {
	Policy string `yaml:"Policy"`
}

type routerSection struct {
	NumberOfConnectionsPerBatcher int        `yaml:"NumberOfConnectionsPerBatcher"`
	NumberOfStreamsPerConnection  int        `yaml:"NumberOfStreamsPerConnection"`
	Throttling                    throttling `yaml:"Throttling"`
}

type batcherSection struct {
	ShardID          int    `yaml:"ShardID"`
	BatchSequenceGap int    `yaml:"BatchSequenceGap"`
	MemPoolMaxSize   int    `yaml:"MemPoolMaxSize"`
	SubmitTimeout    string `yaml:"SubmitTimeout"`
}

type consensusSection struct {
	WALDir string `yaml:"WALDir"`
}

type assemblerSection struct {
	PrefetchBufferMemoryBytes int    `yaml:"PrefetchBufferMemoryBytes"`
	RestartLedgerScanTimeout  string `yaml:"RestartLedgerScanTimeout"`
	PrefetchEvictionTtl       string `yaml:"PrefetchEvictionTtl"`
	PopWaitMonitorTimeout     string `yaml:"PopWaitMonitorTimeout"`
	ReplicationChannelSize    int    `yaml:"ReplicationChannelSize"`
	BatchRequestsChannelSize  int    `yaml:"BatchRequestsChannelSize"`
}

type operationsTLS struct {
	Enabled            bool `yaml:"Enabled"`
	ClientAuthRequired bool `yaml:"ClientAuthRequired"`
}

type profile struct {
	Enabled bool `yaml:"Enabled"`
}

type operations struct {
	ListenPort    int           `yaml:"ListenPort"`
	ListenAddress string        `yaml:"ListenAddress"`
	TLS           operationsTLS `yaml:"TLS"`
	Profile       profile       `yaml:"Profile"`
}

type metrics struct {
	Provider           string `yaml:"Provider"`
	MetricsLogInterval string `yaml:"MetricsLogInterval"`
}

type localConfig struct {
	PartyID    int               `yaml:"PartyID"`
	General    general           `yaml:"General"`
	FileStore  fileStore         `yaml:"FileStore"`
	Router     *routerSection    `yaml:"Router,omitempty"`
	Batcher    *batcherSection   `yaml:"Batcher,omitempty"`
	Consensus  *consensusSection `yaml:"Consensus,omitempty"`
	Assembler  *assemblerSection `yaml:"Assembler,omitempty"`
	Operations operations        `yaml:"Operations"`
	Metrics    metrics           `yaml:"Metrics"`
}

// clientAuthRequired reports whether the role's server asks for a client certificate.
// It follows the configuration the release generates for itself.
func (r Role) clientAuthRequired() bool {
	return r == RoleRouter || r == RoleAssembler
}

// LocalConfigYAML renders the configuration a node reads when it starts, the file
// run_all.sh passes to its process.
//
// The settings that are not nwo's business keep the values of the configuration
// armageddon generates for the release in use. What nwo decides is the ports, which
// have to agree with the shared configuration; the identity, which is the orderer's
// own rather than one armageddon would mint; and the block the node bootstraps from,
// which is the config block the committers and the FSC nodes also boot from.
func LocalConfigYAML(n Node) ([]byte, error) {
	if n.PartyID < 1 {
		return nil, errors.Errorf("party ids count from one, got %d", n.PartyID)
	}

	cfg := localConfig{
		PartyID: n.PartyID,
		General: general{
			ListenAddress: "0.0.0.0",
			ListenPort:    n.ListenPort,
			TLS: tlsConfig{
				Enabled:            true,
				PrivateKey:         filepath.Join(n.TLSDir, "server.key"),
				Certificate:        filepath.Join(n.TLSDir, "server.crt"),
				RootCAs:            []string{filepath.Join(n.TLSDir, "ca.crt")},
				ClientAuthRequired: n.Role.clientAuthRequired(),
			},
			Keepalive: keepalive{
				ClientInterval: "1m0s", ClientTimeout: "20s",
				ServerInterval: "2h0m0s", ServerTimeout: "20s", ServerMinInterval: "1m0s",
			},
			Backoff:        backoff{BaseDelay: "1s", Multiplier: 1.6, MaxDelay: "2m0s"},
			MaxRecvMsgSize: 104857600,
			MaxSendMsgSize: 104857600,
			Bootstrap:      bootstrap{Method: "block", File: n.BootstrapBlock},
			Cluster: cluster{
				ClientCertificate: filepath.Join(n.TLSDir, "server.crt"),
				ClientPrivateKey:  filepath.Join(n.TLSDir, "server.key"),
			},
			LocalMSPDir: n.MSPDir,
			LocalMSPID:  n.MSPID,
			BCCSP:       bccsp{Default: "SW", SW: bccspSW{Security: 256, Hash: "SHA2"}},
			LogSpec:     "info",
		},
		FileStore: fileStore{Location: n.StorageDir},
		Operations: operations{
			ListenPort: n.OperationsPort, ListenAddress: "0.0.0.0",
			Profile: profile{Enabled: true},
		},
		Metrics: metrics{Provider: "prometheus", MetricsLogInterval: "10s"},
	}

	switch n.Role {
	case RoleRouter:
		cfg.Router = &routerSection{
			NumberOfConnectionsPerBatcher: 10,
			NumberOfStreamsPerConnection:  5,
			Throttling:                    throttling{Policy: "disabled"},
		}
	case RoleBatcher:
		cfg.Batcher = &batcherSection{
			ShardID: shardID, BatchSequenceGap: 10,
			MemPoolMaxSize: 1000000, SubmitTimeout: "500ms",
		}
	case RoleConsenter:
		c := &cfg.General.Cluster
		c.SendBufferSize = 2000
		c.RPCTimeout = "1m0s"
		c.ReplicationBufferSize = 52428800
		c.ReplicationMaxRetryInterval = "10s"
		c.ReplicationMinRetryInterval = "200ms"
		c.ReplicationMaxRetryDuration = "1m0s"
		c.CertExpirationWarningThreshold = "168h0m0s"
		cfg.Consensus = &consensusSection{WALDir: filepath.Join(n.StorageDir, "wal")}
	case RoleAssembler:
		cfg.Assembler = &assemblerSection{
			PrefetchBufferMemoryBytes: 1073741824,
			RestartLedgerScanTimeout:  "5s",
			PrefetchEvictionTtl:       "1h0m0s",
			PopWaitMonitorTimeout:     "1s",
			ReplicationChannelSize:    100,
			BatchRequestsChannelSize:  1000,
		}
	default:
		return nil, errors.Errorf("unknown Arma role [%s]", n.Role)
	}

	return yaml.Marshal(cfg)
}
