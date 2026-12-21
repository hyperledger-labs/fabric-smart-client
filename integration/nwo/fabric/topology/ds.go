/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package topology

import (
	"fmt"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/internal/fabric/config"
)

type PeerType string

const (
	FabricPeer PeerType = "FabricPeer"
	FSCPeer    PeerType = "FSCNode"
)

type Logging struct {
	Spec   string `yaml:"spec,omitempty"`
	Format string `yaml:"format,omitempty"`
}

type UserSpec struct {
	Name string `yaml:"Name"`
	HSM  bool   `yaml:"HSM"`
}

// Organization models information about an Organization. It includes
// the information needed to populate an MSP with cryptogen.
type Organization struct {
	ID            string     `yaml:"id,omitempty"`
	MSPID         string     `yaml:"msp_id,omitempty"`
	MSPType       string     `yaml:"msp_type,omitempty"`
	Name          string     `yaml:"name,omitempty"`
	Domain        string     `yaml:"domain,omitempty"`
	EnableNodeOUs bool       `yaml:"enable_node_organizational_units"`
	Users         int        `yaml:"users,omitempty"`
	UserSpecs     []UserSpec `yaml:"Specs,omitempty"`
	CA            *CA        `yaml:"ca,omitempty"`
	// PublicKeyAlgorithm is the signing-key algorithm of the organization's
	// signing CA, peers and users, the Admin and its FSC nodes' identities
	// included: "ecdsa" (the default when empty), "mldsa44", "mldsa65" or
	// "mldsa87". Orderer organizations stay ECDSA, and cryptogen rejects ML-DSA
	// for an HSM peer or user.
	PublicKeyAlgorithm string `yaml:"public_key_algorithm,omitempty"`
	// TLSPublicKeyAlgorithm is the TLS-key algorithm of the organization's TLS
	// CA, peers and users, with the same values. An ML-DSA TLS certificate needs
	// TLS 1.3.
	TLSPublicKeyAlgorithm string `yaml:"tls_public_key_algorithm,omitempty"`
	// IdemixAries makes an Idemix organization issue Aries (BBS+) credentials
	// on BLS12_381_BBS instead of dlog credentials on FP256BN_AMCL. FSC nodes
	// verify both; Fabric 3.1 orderers and peers reject a channel configuration
	// that holds an Aries Idemix MSP.
	IdemixAries bool `yaml:"idemix_aries,omitempty"`
}

type CA struct {
	Hostname string `yaml:"hostname,omitempty"`
}

// A Consortium is a named collection of Organizations. It is used to populate
// the Orderer genesis block profile.
type Consortium struct {
	Name          string   `yaml:"name,omitempty"`
	Organizations []string `yaml:"organizations,omitempty"`
}

// Consensus names the ordering service type of a network: "etcdraft", which
// fabric.NewTopologyWithName sets, "BFT" for SmartBFT, or "arma" for Chaguar. A BFT
// network needs the V3_0 channel capability on its profiles, and FSC's BFT broadcaster
// needs at least four orderers.
type Consensus struct {
	Type                        string `yaml:"type,omitempty"`
	ChannelParticipationEnabled bool   `yaml:"channel_participation_enabled,omitempty"`
	// ArmaSharedConfig is the path to the Arma shared configuration binary that
	// armageddon createSharedConfigProto writes. configtxgen puts it in the config
	// block as the consensus metadata, which is what every Arma node, committer and
	// FSC node then boots from. Empty for a network that does not run Arma, including
	// the networks that set the arma consensus type but order through a
	// mock service: configtxgen fails on a path that points at nothing.
	ArmaSharedConfig string `yaml:"arma_shared_config,omitempty"`
}

// Channel associates a channel name with a configtxgen profile name.
type Channel struct {
	Name        string `yaml:"name,omitempty"`
	Profile     string `yaml:"profile,omitempty"`
	BaseProfile string `yaml:"baseprofile,omitempty"`
	Default     bool   `yaml:"default,omitempty"`
}

// Orderer defines an orderer instance and its owning organization.
type Orderer struct {
	Name         string `yaml:"name,omitempty"`
	Organization string `yaml:"organization,omitempty"`
	//nolint:revive // var-naming: renaming this exported struct field would collide with the ID() method below; an API break either way; see follow-up
	Id int `yaml:"id,omitempty"`
}

// ID provides a unique identifier for an orderer instance.
func (o Orderer) ID() string {
	return fmt.Sprintf("%s.%s", o.Organization, o.Name)
}

type PostRunInvocation struct {
	FunctionName   string
	ExpectedResult any
	Args           [][]byte
}

type ChannelChaincode struct {
	Chaincode          Chaincode           `yaml:"chaincode,omitempty"`
	Channel            string              `yaml:"channel,omitempty"`
	Peers              []string            `yaml:"peers,omitempty"`
	PostRunInvocations []PostRunInvocation `yaml:"postruninvocations,omitempty"`
}

func (c *ChannelChaincode) AddPostRunInvocation(functionName string, expectedResult any, args ...[]byte) {
	c.PostRunInvocations = append(c.PostRunInvocations, PostRunInvocation{
		FunctionName:   functionName,
		ExpectedResult: expectedResult,
		Args:           args,
	})
}

type Policy struct {
	Name string
	Type string
	Rule string
}

type BCCSP = config.BCCSP

type SoftwareProvider = config.SoftwareProvider

type PKCS11 = config.PKCS11

type KeyIDMapping = config.KeyIDMapping

type PeerIdentity struct {
	ID           string
	Default      bool
	EnrollmentID string
	MSPType      string
	MSPID        string
	CacheSize    int
	Org          string
	Path         string `yaml:"path,omitempty"`
	Opts         *BCCSP `yaml:"opts,omitempty"`
}

// Peer defines a peer instance, its owning organization, and the list of
// channels that the peer should be joined to.
type Peer struct {
	Name            string          `yaml:"name,omitempty"`
	Organization    string          `yaml:"organization,omitempty"`
	Type            PeerType        `yaml:"type,omitempty"`
	Bootstrap       bool            `yaml:"bootstrap,omitempty"`
	Role            string          `yaml:"role,omitempty"`
	Channels        []*PeerChannel  `yaml:"channels,omitempty"`
	DefaultIdentity string          `yaml:"defaultMSP,omitempty"`
	Identities      []*PeerIdentity `yaml:"identities,omitempty"`
	Usage           string          `yaml:"usage,omitempty"`
	SkipInit        bool            `yaml:"skipinit,omitempty"`
	SkipRunning     bool            `yaml:"skiprunning,omitempty"`
	TLSDisabled     bool            `yaml:"tlsdisabled,omitempty"`
	Hostname        string          `yaml:"hostname,omitempty"`
	DevMode         bool
	DefaultNetwork  bool       `yaml:"-"`
	FSCNode         *node.Node `yaml:"-"`
}

// ID provides a unique identifier for a peer instance.
func (p *Peer) ID() string {
	return fmt.Sprintf("%s.%s", p.Organization, p.Name)
}

// Anchor returns true if this peer is an anchor for any channel it has joined.
func (p *Peer) Anchor() bool {
	for _, c := range p.Channels {
		if c.Anchor {
			return true
		}
	}
	return false
}

// onChannel reports whether the peer is joined to the named channel.
func (p *Peer) onChannel(name string) bool {
	for _, c := range p.Channels {
		if c.Name == name {
			return true
		}
	}
	return false
}

// PeerChannel names of the channel a peer should be joined to and whether or
// not the peer should be an anchor for the channel.
type PeerChannel struct {
	Name   string `yaml:"name,omitempty"`
	Anchor bool   `yaml:"anchor"`
}

// Profile encapsulates basic information for a configtxgen profile.
type Profile struct {
	Name                string    `yaml:"name,omitempty"`
	Orderers            []string  `yaml:"orderers,omitempty"`
	Consortium          string    `yaml:"consortium,omitempty"`
	Organizations       []string  `yaml:"organizations,omitempty"`
	AppCapabilities     []string  `yaml:"app_capabilities,omitempty"`
	ChannelCapabilities []string  `yaml:"channel_capabilities,omitempty"`
	Policies            []*Policy `yaml:"policies,omitempty"`
	Blocks              *Blocks   `yaml:"blocks,omitempty"`
	SmartBFT            *SmartBFT `yaml:"smart_bft,omitempty"`
}

// Blocks defines block cutting config.
type Blocks struct {
	BatchTimeout      int `yaml:"batch_timeout,omitempty"`
	MaxMessageCount   int `yaml:"max_message_count,omitempty"`
	AbsoluteMaxBytes  int `yaml:"absolute_max_bytes,omitempty"`
	PreferredMaxBytes int `yaml:"preferred_max_bytes,omitempty"`
}

// SmartBFT defines the configuration of smartBFT options.
type SmartBFT struct {
	LeaderHeartbeatTimeout int `yaml:"leader_heartbeat_timeout,omitempty"`
	LeaderHeartbeatCount   int `yaml:"leader_heartbeat_count,omitempty"`
}
