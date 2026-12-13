/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package api

import (
	"context"

	dto "github.com/prometheus/client_model/go"
	"github.com/tedsuo/ifrit/grouper"
	"go.yaml.in/yaml/v3"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/client"
)

type (
	PortName string
	Ports    map[PortName]uint16
)

type (
	ExtensionName string
	Extensions    map[ExtensionName][]string
)

const (
	FabricExtension ExtensionName = "FabricExtension"
)

// Topology represents a topology of a given network type (fabric, fsc, etc...)
type Topology interface {
	Name() string
	// Type returns the type of network this topology refers to
	Type() string
}

type Topologies struct {
	Topologies []Topology `yaml:"topologies,omitempty"`
}

func (t *Topologies) Export() ([]byte, error) {
	return yaml.Marshal(t)
}

type Context interface {
	RootDir() string
	ReservePort() uint16

	AddPlatform(platform Platform)
	PlatformByName(name string) Platform
	PlatformsByType(typ string) []Platform

	AddExtension(id string, extension ExtensionName, s string)
	ExtensionsByPeerID(name string) Extensions

	PortsByPeerID(prefix, id string) Ports
	SetPortsByPeerID(prefix, id string, ports Ports)
	HostByPeerID(prefix, id string) string
	SetHostByPeerID(prefix, id, host string)

	PortsByOrdererID(prefix, id string) Ports
	SetPortsByOrdererID(prefix, id string, ports Ports)
	HostByOrdererID(prefix, id string) string
	SetHostByOrdererID(prefix, id, host string)

	AddIdentityAlias(name, alias string)
	TopologyByName(name string) Topology
	SetConnectionConfig(name string, cc *grpcconn.ConnectionConfig)
	SetClientSigningIdentity(name string, id view.SerializableSigner)
	SetAdminSigningIdentity(name string, id view.SerializableSigner)
	SetViewIdentity(name string, cert []byte)
	ConnectionConfig(name string) *grpcconn.ConnectionConfig
	ClientSigningIdentity(name string) view.SerializableSigner
	SetViewClient(name string, c RemoteViewClient)
	SetWebClient(name string, c WebClient)
	SetCLI(name string, client ViewClient)
	GetViewIdentityAliases(name string) []string
	AdminSigningIdentity(name string) view.SerializableSigner
	IgnoreSigHUP() bool
}

type Builder interface {
	Build(path string) string
}

// ViewClient calls a node's views.
type ViewClient interface {
	// CallView calls view fid with input in and returns its result; ctx bounds the call.
	CallView(ctx context.Context, fid string, in []byte) (any, error)
}

// RemoteViewClient calls a node's views through its view service, over gRPC or HTTP.
type RemoteViewClient interface {
	ViewClient
	// StreamCallView calls view fid with input and returns a stream to communicate with it;
	// ctx bounds the whole stream.
	StreamCallView(ctx context.Context, fid string, input []byte) (*client.Stream, error)
}

// WebClient calls a node's views through the view service's HTTP binding, reads the
// node's metrics from its operations endpoint, and probes its readiness.
type WebClient interface {
	RemoteViewClient
	Metrics() (map[string]*dto.MetricFamily, error)
	// Ready returns nil when the node's GET /readyz answers 200.
	Ready() error
}

type Platform interface {
	Name() string
	Type() string

	GenerateConfigTree()
	GenerateArtifacts()
	Load()

	Members() []grouper.Member
	PostRun(load bool)
	Cleanup()
}

type PlatformFactory interface {
	Name() string
	New(registry Context, t Topology, builder Builder) Platform
}
