/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"slices"
	"time"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/internal/view/services/comm/host/websocket"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
)

const (
	TopologyName = "fsc"
)

// Logging holds the logging settings rendered into every node's core.yaml under logging.
type Logging struct {
	Spec         string `yaml:"spec,omitempty"`
	Format       string `yaml:"format,omitempty"`
	OtelSanitize bool   `yaml:"otelSanitize,omitempty"`
}

// P2P holds the topology-wide P2P settings rendered into every node's core.yaml under fsc.p2p.
// A zero or negative value leaves the key out, so the node default applies.
type P2P struct {
	// MaxRecvMsgSize is the largest incoming P2P message in bytes (fsc.p2p.maxRecvMsgSize).
	MaxRecvMsgSize int `yaml:"maxRecvMsgSize,omitempty"`
	// MaxSendMsgSize is the largest outgoing P2P message in bytes (fsc.p2p.maxSendMsgSize).
	MaxSendMsgSize int `yaml:"maxSendMsgSize,omitempty"`
}

// Shutdown holds the fsc.shutdown timeouts rendered into every node's core.yaml. The defaults
// of NewTopology are shorter than the node's, so that a test that stops a node with a view still
// running does not wait the production drain.
type Shutdown struct {
	// DrainTimeout bounds the wait for running views when a node stops (fsc.shutdown.drainTimeout).
	DrainTimeout time.Duration `yaml:"drainTimeout,omitempty"`
	// TeardownTimeout bounds the wait for the SDKs to stop (fsc.shutdown.teardownTimeout).
	TeardownTimeout time.Duration `yaml:"teardownTimeout,omitempty"`
}

type P2PCommunicationType = string

// The P2P communication types a topology can run on. nwo does not link the libp2p host: a
// topology that runs on LibP2P installs it on its nodes with nwo/fsc/support/libp2p.
const (
	LibP2P    P2PCommunicationType = "libp2p"
	WebSocket P2PCommunicationType = websocket.P2PCommunicationType
)

type Topology struct {
	TopologyName         string               `yaml:"name,omitempty"`
	TopologyType         string               `yaml:"type,omitempty"`
	Nodes                []*node.Node         `yaml:"peers,omitempty"`
	GRPCLogging          bool                 `yaml:"grpcLogging,omitempty"`
	Logging              *Logging             `yaml:"logging,omitempty"`
	LogToFile            bool                 `yaml:"logToFile,omitempty"`
	Templates            Templates            `yaml:"templates,omitempty"`
	Monitoring           Monitoring           `yaml:"monitoring,omitempty"`
	P2PCommunicationType P2PCommunicationType `yaml:"p2p_communication_type,omitempty"`
	// P2P holds the P2P message-size limits applied to every FSC node of the topology.
	P2P P2P `yaml:"p2p,omitempty"`
	// Shutdown holds the shutdown timeouts applied to every FSC node of the topology.
	Shutdown Shutdown `yaml:"shutdown,omitempty"`
	// WebEnabled is used to activate the FSC web server
	WebEnabled bool `yaml:"web_enabled,omitempty"`
}

type Monitoring struct {
	TracingType          tracing.TracerType `yaml:"tracingType,omitempty"`
	TracingEndpoint      string             `yaml:"tracingEndpoint,omitempty"`
	TracingSamplingRatio float64            `yaml:"tracingSamplingRatio,omitempty"`
	MetricsType          string             `yaml:"metricsType,omitempty"`
	TLS                  bool               `yaml:"tls,omitempty"`
}

// NewTopology returns an empty FSC network topology.
func NewTopology() *Topology {
	return &Topology{
		TopologyName: TopologyName,
		TopologyType: TopologyName,
		Nodes:        []*node.Node{},
		Logging: &Logging{
			Spec:         "grpc=error:libp2p=warn:info",
			OtelSanitize: false,
		},
		Monitoring: Monitoring{
			MetricsType: "none",
			TLS:         true,
		},
		P2PCommunicationType: WebSocket,
		Shutdown:             Shutdown{DrainTimeout: 5 * time.Second, TeardownTimeout: 10 * time.Second},
	}
}

// SetLogging sets logging.spec and logging.format of every FSC node of the topology; an empty
// argument keeps the current value. The format is written to core.yaml as given, so a pattern
// must be YAML-quoted ("'%{time} %{message}'"); "json" needs no quotes. Without a format, a
// node uses the default pattern of Fabric's flogging.
func (t *Topology) SetLogging(spec, format string) {
	l := &Logging{}
	if len(spec) != 0 {
		l.Spec = spec
	} else {
		l.Spec = t.Logging.Spec
	}
	if len(format) != 0 {
		l.Format = format
	} else {
		l.Format = t.Logging.Format
	}
	l.OtelSanitize = t.Logging.OtelSanitize
	t.Logging = l
}

// SetP2PMessageSizeLimits sets, in bytes, the maximum incoming and outgoing P2P message sizes
// (fsc.p2p.maxRecvMsgSize and fsc.p2p.maxSendMsgSize) for every FSC node of the topology.
// A zero or negative value leaves the corresponding limit at the node default.
// It must be called before the network is generated.
func (t *Topology) SetP2PMessageSizeLimits(maxRecv, maxSend int) {
	t.P2P.MaxRecvMsgSize = max(maxRecv, 0)
	t.P2P.MaxSendMsgSize = max(maxSend, 0)
}

func (t *Topology) Name() string {
	return t.TopologyName
}

func (t *Topology) Type() string {
	return t.TopologyType
}

// AddNodeFromTemplate adds a new node with the passed name and template
func (t *Topology) AddNodeFromTemplate(name string, template *node.Node) *node.Node {
	n := node.NewNodeFromTemplate(name, template)
	return t.addNode(n)
}

// AddNodeByName adds an empty new node with the passed name
func (t *Topology) AddNodeByName(name string) *node.Node {
	n := node.NewNode(name)
	return t.addNode(n)
}

func (*Topology) NewTemplate(name string) *node.Node {
	n := node.NewNode(name)
	return n
}

func (t *Topology) ListNodes(ids ...string) []*node.Node {
	if len(ids) == 0 {
		return t.Nodes
	}
	var res []*node.Node
	for _, n := range t.Nodes {
		if slices.Contains(ids, n.Name) {
			res = append(res, n)
		}
	}
	return res
}

func (t *Topology) EnableTracing(typ tracing.TracerType) {
	t.EnableTracingWithRatio(typ, 1)
}

func (t *Topology) EnableTracingWithRatio(typ tracing.TracerType, ratio float64) {
	t.Monitoring.TracingType = typ
	t.Monitoring.TracingSamplingRatio = ratio
}

func (t *Topology) EnableLogToFile() {
	t.LogToFile = true
}

func (t *Topology) EnablePrometheusMetrics() {
	t.Monitoring.MetricsType = "prometheus"
	t.WebEnabled = true
}

func (t *Topology) DisablePrometheusTLS() {
	t.Monitoring.TLS = false
}

// AddModules adds mods to every node of the topology, as node.Node.AddModules does.
func (t *Topology) AddModules(mods ...driver.Module) {
	for _, n := range t.Nodes {
		n.AddModules(mods...)
	}
}

func (t *Topology) AddSDK(sdk driver.SDK) {
	for _, n := range t.Nodes {
		n.AddSDK(sdk)
	}
}

func (t *Topology) AddSDKWithExtensions(base driver.SDK, extensions ...driver.SDK) {
	for _, n := range t.Nodes {
		n.AddSDKWithBase(base, extensions...)
	}
}

func (t *Topology) addNode(node *node.Node) *node.Node {
	t.Nodes = append(t.Nodes, node)
	return node
}
