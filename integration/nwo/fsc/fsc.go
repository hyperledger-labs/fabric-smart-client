/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/onsi/gomega/gexec"
	"github.com/tedsuo/ifrit"
	"github.com/tedsuo/ifrit/grouper"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/client"
	viewclient "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/cmd/commands/view"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/pkcs11"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/runner"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/commands"
	nwonode "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/monitoring/otlp"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view"
	vconfig "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/grpcconn"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/postgres/postgrestest"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/sqlstore/sqlite"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/tracing"
	viewserviceclient "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice/client"
)

var logger = logging.MustGetLogger()

const (
	ListenPort api.PortName = "Listen" // Port at which the fsc node might listen for some service
	ViewPort   api.PortName = "View"   // Port at which the View Service Server respond
	P2PPort    api.PortName = "P2P"    // Port at which the P2P Communication Layer respond
	WebPort    api.PortName = "Web"    // Port at which the Web Server respond
)

func WithReplicationFactor(factor int) nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put("Replication", factor)
		return nil
	}
}

// WithLoadBalancer puts the node's replicas behind a round-robin TCP proxy, whose address
// the other nodes resolve as the node's P2P address.
func WithLoadBalancer() nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put("LoadBalancer", true)
		return nil
	}
}

// WithTLSReloadInterval sets fsc.tls.reloadInterval, so the node's gRPC, web and metrics
// listeners re-read their TLS certificate and key every d and serve a renewed pair without a
// restart. Without it the node never re-reads them.
func WithTLSReloadInterval(d time.Duration) nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put("TLSReloadInterval", d)
		return nil
	}
}

// WithOrganization places the node in the organization name, which gets its own CA, MSP ID
// name+"MSP" and domain name+".example.com". Nodes without it are in the organization fsc.
// name must not contain a dot: nwo names a node's process <organization>.<node>.<replica>.
func WithOrganization(name string) nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put(nwonode.OrganizationKey, name)
		return nil
	}
}

// WithPublicKeyAlgorithm sets the signing-key algorithm of the node's identity
// (fsc.identity.cert.file/key.file, and the key its WebSocket transport presents for mutual
// TLS): ecdsa, mldsa44, mldsa65 or mldsa87. The default is ecdsa.
func WithPublicKeyAlgorithm(alg string) nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put(nwonode.PublicKeyAlgorithmKey, alg)
		return nil
	}
}

// WithIdentityInHSM generates the key of the node's identity in the PKCS#11 token that
// pkcs11.FindPKCS11Lib finds, such as SoftHSM, and runs the node with fsc.identity.type
// pkcs11. The harness then calls the node's views as the node's admin. It needs the pkcs11
// build tag and an ECDSA identity, and the websocket host.
func WithIdentityInHSM() nwonode.Option {
	return func(o *nwonode.Options) error {
		o.Put(nwonode.IdentityInHSMKey, true)
		return nil
	}
}

func WithAlias(alias string) nwonode.Option {
	return func(o *nwonode.Options) error {
		o.AddAlias(alias)
		return nil
	}
}

type Platform struct {
	Context           api.Context
	NetworkID         string
	Builder           *Builder
	Topology          *Topology
	EventuallyTimeout time.Duration

	Organizations            []*nwonode.Organization
	Peers                    []*nwonode.Replica
	Resolvers                []*Resolver
	colorIndex               uint
	metricsAggregatorProcess ifrit.Process
	cleanDB                  func()
	// clientTracer traces the view clients PostRun creates.
	clientTracer tracing.Provider

	// loadBalancers holds, by node name, the proxy address of each node with WithLoadBalancer.
	loadBalancers map[string]string
	proxies       map[string]*common.Proxy

	// releases holds, by replica unique name, the FSC release a replica's binary is built
	// at, see SetRelease. A replica without one runs the current tree.
	releases map[string]string
}

func NewPlatform(registry api.Context, t api.Topology, builderClient BuilderClient) *Platform {
	p := &Platform{
		Context:           registry,
		NetworkID:         common.UniqueName(),
		Builder:           &Builder{client: builderClient},
		Topology:          t.(*Topology),
		EventuallyTimeout: 10 * time.Minute,
	}
	p.CheckTopology()
	return p
}

func (*Platform) Name() string {
	return TopologyName
}

func (*Platform) Type() string {
	return TopologyName
}

func (p *Platform) GenerateConfigTree() {
	p.GenerateCryptoConfig()
}

func (p *Platform) GenerateArtifacts() {
	sess, err := p.Cryptogen(commands.Generate{
		Config: p.CryptoConfigPath(),
		Output: p.CryptoPath(),
	})
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Eventually(sess, p.EventuallyTimeout).Should(gexec.Exit(0))

	p.ConcatenateTLSCACertificates()

	p.GenerateResolverMap()

	p.generatePostgresConfiguration()

	// Generate core.yaml for all fsc nodes by including all the additional configurations coming
	// from other platforms
	for _, peer := range p.Peers {
		address := p.PeerAddress(peer, ListenPort)
		p.setIdentities(address, peer)

		p.GenerateCoreConfig(peer)

		cert, key := p.ClientIdentity(peer.Peer)
		c := viewclient.Config{
			Version: 0,
			Address: p.PeerAddress(peer, ListenPort),
			TLSConfig: viewclient.TLSConfig{
				PeerCACertPath: path.Join(p.NodeLocalTLSDir(peer.Peer), "ca.crt"),
				Timeout:        10 * time.Minute,
			},
			SignerConfig: viewclient.SignerConfig{IdentityPath: cert, KeyPath: key},
		}
		gomega.Expect(c.ToFile(p.NodeClientConfigPath(peer))).ToNot(gomega.HaveOccurred())
	}

	// Generate commands
	for _, node := range p.Peers {
		if len(node.ExecutablePath) == 0 {
			p.GenerateCmd(nil, node)
		}
	}
}

// generatePostgresConfiguration allocates network ports for the postgres databases spawned by NWO.
// It finds all postgres databases via their unique db names and assigns a free network port to it,
// then it updates each fsc node configuration with the updated port details.
func (p *Platform) generatePostgresConfiguration() {
	dbPorts := make(map[string]string)

	// search all unique postgres instances available in our topology
	for _, peer := range p.Peers {
		for n, pp := range peer.Options.GetPostgresPersistences() {
			cfg, err := postgrestest.ConfigFromDataSource(pp.DataSource)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			// if we have seen this db already, we update the node's configuration; otherwise reserve a free port
			port, ok := dbPorts[cfg.DBName]
			if !ok {
				port = strconv.Itoa(int(p.Context.ReservePort()))
				dbPorts[cfg.DBName] = port
			}

			// update the port in the node options,
			// so we store it below in the core.yaml
			cfg.Port = port
			pp.DataSource = cfg.DataSource()
			if pp.TLS {
				// startPostgres writes the CA there before the database and the node start
				pp.TLSRootCertPath = filepath.Join(p.postgresTLSDir(cfg.DBName), "ca.crt")
			}
			peer.Options.PutPostgresPersistence(n, *pp)
		}
	}
}

func (p *Platform) setIdentities(address string, peer *nwonode.Replica) {
	caPath := path.Join(p.NodeLocalTLSDir(peer.Peer), "ca.crt")
	caPEM, err := os.ReadFile(caPath)
	gomega.Expect(err).ToNot(gomega.HaveOccurred(), "failed reading %s", caPath)
	cc := &grpcconn.ConnectionConfig{
		Address:           address,
		ConnectionTimeout: 10 * time.Minute,
		TLS: grpcconn.SecureOptions{
			UseTLS:        true,
			ServerRootCAs: [][]byte{caPEM},
		},
	}
	p.Context.SetConnectionConfig(peer.UniqueName, cc)

	clientID, err := p.GetSigningIdentity(peer.Peer)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	p.Context.SetClientSigningIdentity(peer.Name, clientID)

	adminID, err := p.GetAdminSigningIdentity(peer.Peer)
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	p.Context.SetAdminSigningIdentity(peer.Name, adminID)

	cert, err := os.ReadFile(p.LocalMSPIdentityCert(peer.Peer))
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	p.Context.SetViewIdentity(peer.Name, cert)
}

func (*Platform) Load() {
}

func (p *Platform) Members() []grouper.Member {
	members := make([]grouper.Member, 0, len(p.Peers))
	for _, node := range p.Peers {
		members = append(members, grouper.Member{Name: node.ID(), Runner: p.FSCNodeRunner(node)})
	}
	return members
}

func (p *Platform) PreRun() {
	startPostgres(p)
	p.startLoadBalancers()
}

// startLoadBalancers starts the proxy of each node in loadBalancers, forwarding to the
// P2P port of every replica of the node.
func (p *Platform) startLoadBalancers() {
	p.proxies = map[string]*common.Proxy{}
	for name, address := range p.loadBalancers {
		var backends []string
		for _, peer := range p.Peers {
			if peer.Name == name {
				backends = append(backends, p.PeerAddress(peer, P2PPort))
			}
		}
		proxy, err := common.StartProxy(address, backends...)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		p.proxies[name] = proxy
	}
}

// LoadBalancer returns the proxy in front of the replicas of the named node, or nil if
// the node has none or the network has not started.
func (p *Platform) LoadBalancer(name string) *common.Proxy {
	return p.proxies[name]
}

// postgresTLSDir is the directory that holds the TLS material of the nwo-started database dbName.
func (p *Platform) postgresTLSDir(dbName string) string {
	return filepath.Join(p.Context.RootDir(), "fsc", "postgres", dbName)
}

// startPostgres spawns a Postgres container for each database as specified via the platform topology.
// A database serves TLS when any persistence that uses it asks for TLS.
// It sets Platform.cleanDB function to allow shutdown of all spawned databases. If an error occurs, we panic
func startPostgres(p *Platform) {
	// find all postgres databases we need to start via node configurations
	configs := make(map[string]*postgrestest.ContainerConfig)
	tls := make(map[string]bool)
	for _, node := range p.Peers {
		for _, sqlOpts := range node.Options.GetPostgresPersistences() {
			c, ok := configs[sqlOpts.DataSource]
			if !ok {
				var err error
				c, err = postgrestest.ConfigFromDataSource(sqlOpts.DataSource)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
				configs[sqlOpts.DataSource] = c
			}
			if sqlOpts.TLS && !tls[sqlOpts.DataSource] {
				tls[sqlOpts.DataSource] = true
				dir := p.postgresTLSDir(c.DBName)
				gomega.Expect(os.MkdirAll(dir, 0o755)).To(gomega.Succeed())
				_, err := postgrestest.EnableTLS(c, dir)
				gomega.Expect(err).ToNot(gomega.HaveOccurred())
			}
		}
	}

	logger.Infof("Starting DBs for following data sources: [%s]...", logging.Keys(configs))

	closeFuncs := make([]func(), 0, len(configs))

	// start all postgres instances
	for _, c := range configs {
		// StartPostgres forwards the container's lines from before it waits for the
		// database, so a database that fails to start still shows why.
		l := postgresLogger{gexec.NewPrefixedWriter("["+c.DBName+"] ", ginkgo.GinkgoWriter)}
		// we ignore the returned connection str
		closeFunc, _, err := postgrestest.StartPostgres(context.TODO(), c, l)
		if err != nil {
			// close all started instances
			for _, f := range closeFuncs {
				f()
			}
			// we cannot start the database, thus no way to move on
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
		}
		closeFuncs = append(closeFuncs, closeFunc)
	}

	// merge all close functions
	p.cleanDB = func() {
		for _, f := range closeFuncs {
			if f != nil {
				f()
			}
		}
	}
}

func (p *Platform) PostRun(bool) {
	tracerProvider, err := tracing.NewProviderFromConfig(context.Background(), tracing.Config{
		Provider: p.Topology.Monitoring.TracingType,
		File: tracing.FileConfig{
			Path: "./client-trace.out",
		},
		Otlp: tracing.OtlpConfig{
			Address: fmt.Sprintf("0.0.0.0:%d", otlp.JaegerCollectorPort),
		},
		Sampling: tracing.SamplingConfig{Ratio: p.Topology.Monitoring.TracingSamplingRatio},
	})
	if err != nil {
		panic(err)
	}

	p.clientTracer = tracerProvider
	for _, node := range p.Peers {
		p.setClients(node)
	}
}

// setClients reads node's identities and sets its view clients, gRPC, web and CLI, in the
// context, under its name, replica ID and aliases.
func (p *Platform) setClients(node *nwonode.Replica) {
	k := p.koanf(node)
	p.setIdentities(k.String("fsc.grpc.address"), node)

	// GRPC client
	grpcClient, err := viewserviceclient.NewClient(
		&viewserviceclient.Config{
			ID:               k.String(vconfig.IDKey),
			ConnectionConfig: p.Context.ConnectionConfig(node.UniqueName),
		},
		p.Context.ClientSigningIdentity(node.Name),
		p.clientTracer,
	)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	p.Context.SetViewClient(node.Name, grpcClient)
	p.Context.SetViewClient(node.ID(), grpcClient)
	for _, identity := range p.Context.GetViewIdentityAliases(node.ID()) {
		p.Context.SetViewClient(identity, grpcClient)
	}
	for _, identity := range p.Context.GetViewIdentityAliases(node.Name) {
		p.Context.SetViewClient(identity, grpcClient)
	}
	for _, alias := range node.Aliases {
		p.Context.SetViewClient(alias, grpcClient)
	}

	// Web client: the view service over HTTP, signed as ClientIdentity, and its metrics.
	webCert, webKey := p.ClientIdentity(node.Peer)
	webClient, err := client.NewWebClient(p.NodeDir(node), webCert, webKey, p.clientTracer)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	p.Context.SetWebClient(node.Name, webClient)
	p.Context.SetWebClient(node.ID(), webClient)
	for _, identity := range p.Context.GetViewIdentityAliases(node.ID()) {
		p.Context.SetWebClient(identity, webClient)
	}
	for _, identity := range p.Context.GetViewIdentityAliases(node.Name) {
		p.Context.SetWebClient(identity, webClient)
	}
	for _, alias := range node.Aliases {
		p.Context.SetWebClient(alias, webClient)
	}

	// CLI
	userCert, userKey := p.ClientIdentity(node.Peer)
	cli := &fscCLIViewClient{
		timeout: p.EventuallyTimeout,
		p:       p,
		CMD: commands.View{
			TLSCA:         path.Join(p.NodeLocalTLSDir(node.Peer), "ca.crt"),
			UserCert:      userCert,
			UserKey:       userKey,
			NetworkPrefix: p.NetworkID,
			Server:        p.Context.ConnectionConfig(node.UniqueName).Address,
		},
	}
	p.Context.SetCLI(node.Name, cli)
	p.Context.SetCLI(node.ID(), cli)
}

func (p *Platform) koanf(peer *nwonode.Replica) *koanf.Koanf {
	k := koanf.New(".")
	err := k.Load(file.Provider(p.NodeConfigPath(peer)), yaml.Parser())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	return k
}

func (p *Platform) Cleanup() {
	for _, proxy := range p.proxies {
		_ = proxy.Close()
	}

	if p.metricsAggregatorProcess != nil {
		p.metricsAggregatorProcess.Signal(os.Kill)
	}

	if p.cleanDB != nil {
		p.cleanDB()
	}
}

func (p *Platform) CheckTopology() {
	addOrg := func(orgName string) {
		if p.Organization(orgName) != nil {
			return
		}
		p.Organizations = append(p.Organizations, &nwonode.Organization{
			ID:            orgName,
			Name:          orgName,
			MSPID:         orgName + "MSP",
			Domain:        strings.ToLower(orgName) + ".example.com",
			EnableNodeOUs: false,
			Users:         2,
		})
	}
	addOrg("fsc")
	users := map[string]int{}
	userNames := map[string][]string{}

	if len(p.Topology.Nodes) == 0 {
		return
	}

	for _, node := range p.Topology.Nodes {
		if p.P2PCommunicationType() != WebSocket && node.Options.ReplicationFactor() > 1 {
			panic("replication only supported for websocket p2p communication")
		}
		if node.Options.LoadBalancer() {
			if p.loadBalancers == nil {
				p.loadBalancers = map[string]string{}
			}
			p.loadBalancers[node.Name] = fmt.Sprintf("127.0.0.1:%d", p.Context.ReservePort())
		}
		orgName := cmp.Or(node.Options.Organization(), "fsc")
		addOrg(orgName)
		for _, uniqueName := range node.ReplicaUniqueNames() {
			var extraIdentities []*nwonode.PeerIdentity
			peer := nwonode.NewReplica(&nwonode.Peer{
				Name:            node.Name,
				Organization:    orgName,
				ExecutablePath:  node.ExecutablePath,
				ExtraIdentities: extraIdentities,
				Node:            node,
				Aliases:         node.Options.Aliases(),
			}, uniqueName)
			peer.Admins = []string{
				p.AdminLocalMSPIdentityCert(peer.Peer),
			}
			ports := api.Ports{}
			for _, portName := range PeerPortNames() {
				ports[portName] = p.Context.ReservePort()
			}
			p.Context.SetPortsByPeerID("fsc", peer.ID(), ports)
			p.Context.SetHostByPeerID("fsc", peer.ID(), "127.0.0.1")
			p.Peers = append(p.Peers, peer)
			users[orgName]++
			userNames[orgName] = append(userNames[orgName], node.Name)
		}
	}

	for _, organization := range p.Organizations {
		organization.Users += users[organization.Name]
		organization.UserNames = append(append([]string{}, userNames[organization.Name]...), "User1", "User2")
	}
}

func (p *Platform) OperationAddress(peer *nwonode.Replica) string {
	fabricHost := "fabric"
	if runtime.GOOS == "darwin" {
		fabricHost = "host.docker.internal"
	}
	return net.JoinHostPort(fabricHost, strconv.Itoa(int(p.Context.PortsByPeerID("fsc", peer.ID())[WebPort])))
}

func (p *Platform) InitClients() {
	p.Load()
	p.PostRun(false)
}

func (p *Platform) FSCCLI(command common.Command) (*gexec.Session, error) {
	cmd := common.NewCommand(p.Builder.FSCCLI(), command)
	return p.StartSession(cmd, command.SessionName())
}

func (p *Platform) Cryptogen(command common.Command) (*gexec.Session, error) {
	cmd := common.NewCommand(p.Builder.FSCCLI(), command)
	return p.StartSession(cmd, command.SessionName())
}

func (p *Platform) StartSession(cmd *exec.Cmd, name string) (*gexec.Session, error) {
	ansiColorCode := p.nextColor()
	_, _ = fmt.Fprintf(
		ginkgo.GinkgoWriter,
		"\x1b[33m[d]\x1b[%s[%s]\x1b[0m starting %s %s\n",
		ansiColorCode,
		name,
		filepath.Base(cmd.Args[0]),
		strings.Join(cmd.Args[1:], " "),
	)
	return gexec.Start(
		cmd,
		gexec.NewPrefixedWriter(
			fmt.Sprintf("\x1b[32m[o]\x1b[%s[%s]\x1b[0m ", ansiColorCode, name),
			ginkgo.GinkgoWriter,
		),
		gexec.NewPrefixedWriter(
			fmt.Sprintf("[e]\x1b[%s[%s]\x1b[0m ", ansiColorCode, name),
			ginkgo.GinkgoWriter,
		),
	)
}

func (p *Platform) CryptoConfigPath() string {
	return filepath.Join(p.Context.RootDir(), "fsc", "crypto-config.yaml")
}

func (p *Platform) P2PCommunicationType() P2PCommunicationType {
	if typ := p.Topology.P2PCommunicationType; len(typ) > 0 {
		return typ
	}
	return WebSocket
}

func (p *Platform) GenerateCryptoConfig() {
	gomega.Expect(os.MkdirAll(p.CryptoPath(), 0o755)).NotTo(gomega.HaveOccurred())

	crypto, err := os.Create(p.CryptoConfigPath())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer func() { _ = crypto.Close() }()

	t, err := template.New("crypto").Parse(p.Topology.Templates.CryptoTemplate())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	gomega.Expect(t.Execute(io.MultiWriter(crypto), p)).NotTo(gomega.HaveOccurred())
}

func (p *Platform) GenerateCoreConfig(peer *nwonode.Replica) {
	err := os.MkdirAll(p.NodeDir(peer), 0o755)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	core, err := os.Create(p.NodeConfigPath(peer))
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	defer func() { _ = core.Close() }()

	var extensions []string
	for _, extensionsByPeerID := range p.Context.ExtensionsByPeerID(peer.UniqueName) {
		// if len(extensionsByPeerID) > 1, we need a merge
		if len(extensionsByPeerID) > 1 {
			docs := make([][]byte, len(extensionsByPeerID))
			for i, ext := range extensionsByPeerID {
				docs[i] = []byte(ext)
			}
			bs, err := common.MergeYAML(docs...)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			extensions = append(extensions, string(bs))
		} else {
			extensions = append(extensions, extensionsByPeerID...)
		}
	}

	var resolvers []*Resolver
	// remove myself from the resolvers
	for _, r := range p.Resolvers {
		if r.Name != peer.Name {
			resolvers = append(resolvers, r)
		}
	}

	persistences := GetPersistences(peer.Options, p.NodeStorages(peer.UniqueName))

	t, err := template.New("peer").Funcs(template.FuncMap{
		"Replica":      func() *nwonode.Replica { return peer },
		"Peer":         func() *nwonode.Peer { return peer.Peer },
		"NetworkID":    func() string { return p.NetworkID },
		"Topology":     func() *Topology { return p.Topology },
		"Extensions":   func() []string { return extensions },
		"ToLower":      strings.ToLower,
		"ReplaceAll":   strings.ReplaceAll,
		"Persistences": func() map[driver.PersistenceName]nwonode.PersistenceOpts { return persistences },
		"StorePersistences": func() map[string]driver.PersistenceName {
			return StorePersistences(peer.Options, "fsc")
		},
		"Resolvers":  func() []*Resolver { return resolvers },
		"WebEnabled": func() bool { return p.Topology.WebEnabled },
		"TracingEndpoint": func() string {
			return cmp.Or(p.Topology.Monitoring.TracingEndpoint, fmt.Sprintf("0.0.0.0:%d", otlp.JaegerCollectorPort))
		},
		"SamplingRatio": func() float64 { return p.Topology.Monitoring.TracingSamplingRatio },
	}).
		Parse(p.Topology.Templates.CoreTemplate())
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	gomega.Expect(t.Execute(io.MultiWriter(core), p)).NotTo(gomega.HaveOccurred())
}

// StorePersistences returns, keyed by store, the persistence name that the stores of platform
// use when it is not the default persistence: an entry "kvs" means fsc.kvs.persistence for
// platform "fsc". The stores are those registered as PersistenceKey <platform>_<store>.
func StorePersistences(o *nwonode.Options, platform string) map[string]driver.PersistenceName {
	stores := map[string]driver.PersistenceName{}
	for key, name := range GetPersistenceNames(o, o.GetAllPersistenceKeys()...) {
		if store, ok := strings.CutPrefix(string(key), platform+"_"); ok && name != driver.DefaultPersistence {
			stores[store] = name
		}
	}
	return stores
}

// GetPersistenceNames returns the persistence name of each store key in prefixes: the name set
// with Options.PutPostgresPersistenceName, or otherwise the store's own SQLite persistence.
func GetPersistenceNames(o *nwonode.Options, prefixes ...nwonode.PersistenceKey) map[nwonode.PersistenceKey]driver.PersistenceName {
	names := make(map[nwonode.PersistenceKey]driver.PersistenceName, len(prefixes))
	// Complete all missing persistences with ad hoc sqlite local persistences
	for _, prefix := range prefixes {
		if name, ok := o.GetPersistenceName(prefix); !ok {
			names[prefix] = sqliteName(prefix)
		} else {
			names[prefix] = name
		}
	}

	return names
}

// GetPersistences returns the fsc.persistences blocks of a node whose SQLite files live in dir:
// every Postgres persistence, plus a SQLite persistence for each store key registered with
// Options.PutPersistenceKey that names no persistence.
func GetPersistences(o *nwonode.Options, dir string) map[driver.PersistenceName]nwonode.PersistenceOpts {
	// First map all existing postgres configurations
	ps := o.GetPostgresPersistences()
	persistences := make(map[driver.PersistenceName]nwonode.PersistenceOpts, len(ps))
	for name, opt := range ps {
		persistences[name] = nwonode.PersistenceOpts{
			Type: postgres.Persistence,
			SQL:  opt,
		}
	}

	// Complete all missing persistences with ad hoc sqlite local persistences
	prefixes := o.GetAllPersistenceKeys()
	for _, prefix := range prefixes {
		if _, ok := o.GetPersistenceName(prefix); !ok {
			persistences[sqliteName(prefix)] = nwonode.PersistenceOpts{
				Type: sqlite.Persistence,
				SQL: &nwonode.SQLOpts{
					DataSource: SqlitePath(dir, prefix),
				},
			}
		}
	}

	return persistences
}

func SqlitePath(storages string, prefix nwonode.PersistenceKey) string {
	return path.Join(storages, fmt.Sprintf("%s.sqlite", prefix))
}

func sqliteName(prefix nwonode.PersistenceKey) driver.PersistenceName {
	if driver.PersistenceName(prefix) == driver.DefaultPersistence {
		return driver.DefaultPersistence
	}
	return driver.PersistenceName(fmt.Sprintf("%s_persistence", prefix))
}

func (p *Platform) FSCNodeRunner(node *nwonode.Replica, env ...string) *runner.Runner {
	// set config path
	env = append(env, fmt.Sprintf("FSCNODE_CFG_PATH=%s", p.NodeDir(node)))

	// enable/disable profiler
	profilerEnv := cmp.Or(os.Getenv("FSCNODE_PROFILER"), "FSCNODE_PROFILER=false")
	env = append(env, profilerEnv)

	cmd := p.fscNodeCommand(
		node,
		commands.NodeStart{NodeID: node.ID()},
		"",
		env...,
	)

	config := runner.Config{
		AnsiColorCode:     common.NextColor(),
		Name:              node.ID(),
		Command:           cmd,
		StartCheck:        `Started peer with ID=.*`,
		StartCheckTimeout: 1 * time.Minute,
	}

	if p.Topology.LogToFile {
		logDir := filepath.Join(p.NodeDir(node), "logs")
		// set stdout to a file
		gomega.Expect(os.MkdirAll(logDir, 0o755)).ToNot(gomega.HaveOccurred())
		f, err := os.Create(
			filepath.Join(
				logDir,
				fmt.Sprintf("%s.log", node.Name),
			),
		)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		config.Stdout = f
		config.Stderr = f
	}

	return runner.New(config)
}

func (p *Platform) fscNodeCommand(node *nwonode.Replica, command common.Command, tlsDir string, env ...string) *exec.Cmd {
	if len(node.ExecutablePath) == 0 {
		node.ExecutablePath = p.GenerateCmd(nil, node)
	}
	var bin string
	if release := p.releases[node.UniqueName]; release != "" {
		var err error
		bin, err = p.buildAtRelease(node, release)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	} else {
		bin = p.Builder.Build(node.ExecutablePath)
	}
	cmd := common.NewCommand(bin, command)
	cmd.Env = append(cmd.Env, env...)
	if p.Context.IgnoreSigHUP() {
		cmd.Env = append(cmd.Env, "FSCNODE_SIGHUP_IGNORE=true")
	}
	// cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if p.Topology.GRPCLogging {
		cmd.Env = append(cmd.Env, "GRPC_GO_LOG_VERBOSITY_LEVEL=2")
		cmd.Env = append(cmd.Env, "GRPC_GO_LOG_SEVERITY_LEVEL=debug")
	}
	if common.ClientAuthEnabled(command) {
		certfilePath := filepath.Join(tlsDir, "client.crt")
		keyfilePath := filepath.Join(tlsDir, "client.key")

		cmd.Args = append(cmd.Args, "--certfile", certfilePath)
		cmd.Args = append(cmd.Args, "--keyfile", keyfilePath)
	}

	return cmd
}

// SetRelease makes the replicas id names run a binary built at the FSC release release
// instead of the current tree; see buildAtRelease for the forms release takes. id is a node
// name, which selects all its replicas, or a replica's unique name such as alice.1. An
// empty release selects the current tree again. A running replica keeps its binary until
// it is restarted with a new runner, see FSCNodeRunner.
func (p *Platform) SetRelease(id, release string) {
	found := false
	for _, r := range p.Peers {
		if r.Name == id || r.UniqueName == id {
			if p.releases == nil {
				p.releases = map[string]string{}
			}
			p.releases[r.UniqueName] = release
			found = true
		}
	}
	gomega.Expect(found).To(gomega.BeTrue(), "no FSC node or replica [%s]", id)
}

func (p *Platform) GenerateCmd(output io.Writer, node *nwonode.Replica) string {
	err := os.MkdirAll(p.NodeCmdDir(node), 0o755)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	if output == nil {
		main, err := os.Create(p.NodeCmdPath(node))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		output = main
		defer func() { _ = main.Close() }()
	}

	gomega.Expect(p.renderMain(output, node, p.Topology.Templates.NodeTemplate(), treeModule(), false)).NotTo(gomega.HaveOccurred())
	return p.NodeCmdPackage(node)
}

// renderMain writes the main of node, from the node template text, to output. The template
// imports FSC packages below {{ FSC }}, the module path fsc of the FSC root module the main is
// built against; with legacy, its LegacyNode is true, for a release before v0.32.
func (p *Platform) renderMain(output io.Writer, node *nwonode.Replica, text, fsc string, legacy bool) error {
	t, err := template.New("node").Funcs(template.FuncMap{
		"FSC":         func() string { return fsc },
		"Alias":       func(s string) string { return node.Node.Alias(s) },
		"InstallView": func() bool { return len(node.Node.Responders) != 0 || len(node.Node.Factories) != 0 },
		"LegacyNode":  func() bool { return legacy },
	}).Parse(text)
	if err != nil {
		return err
	}
	return t.Execute(output, struct {
		*Platform
		*nwonode.Replica
	}{p, node})
}

func (p *Platform) NodeDir(peer *nwonode.Replica) string {
	return filepath.Join(p.Context.RootDir(), "fsc", "nodes", peer.UniqueName)
}

func (p *Platform) NodeClientConfigPath(peer *nwonode.Replica) string {
	return filepath.Join(p.Context.RootDir(), "fsc", "nodes", peer.UniqueName, "client-config.yaml")
}

func (p *Platform) NodeStorages(uniqueName string) string {
	return filepath.Join(p.Context.RootDir(), "fsc", "nodes", uniqueName)
}

func (p *Platform) NodeStorageDir(uniqueName, dirName string) string {
	return filepath.Join(p.NodeStorages(uniqueName), dirName)
}

func (p *Platform) NodeConfigPath(peer *nwonode.Replica) string {
	return filepath.Join(p.NodeDir(peer), "core.yaml")
}

func (*Platform) NodeCmdDir(peer *nwonode.Replica) string {
	wd, err := os.Getwd()
	gomega.Expect(err).ToNot(gomega.HaveOccurred())

	return filepath.Join(wd, "out", "cmd", peer.Name)
}

func (*Platform) NodeCmdPackage(peer *nwonode.Replica) string {
	wd, err := os.Getwd()
	gomega.Expect(err).ToNot(gomega.HaveOccurred(), "Failed to get working directory: %s", err)

	// Resolve the import path via the module declared in go.mod, rather than assuming the
	// checkout directory name matches the module name. This keeps things working when the
	// working directory is a git worktree (whose directory is typically named after the
	// branch, e.g. "myrepo-1234", while go.mod still declares "module .../myrepo").
	if modPath, modDir, err := goModuleInfo(wd); err == nil {
		relDir, err := filepath.Rel(modDir, wd)
		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		return filepath.ToSlash(filepath.Join(modPath, relDir, "out", "cmd", peer.Name))
	}

	// Fallback for legacy GOPATH-style checkouts (no go.mod resolvable from wd).
	gopath := os.Getenv("GOPATH")
	if withoutGoPath, ok := strings.CutPrefix(wd, filepath.Join(gopath, "src")); ok {
		return strings.TrimPrefix(
			filepath.Join(withoutGoPath, "out", "cmd", peer.Name),
			string(filepath.Separator),
		)
	}
	return "./" + filepath.ToSlash(filepath.Join("out", "cmd", peer.Name))
}

// goModuleInfo returns the module path and module root directory (as declared in go.mod)
// for the module containing dir.
func goModuleInfo(dir string) (modPath, modDir string, err error) {
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Path}}|{{.Dir}}")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", "", err
	}

	parts := strings.SplitN(strings.TrimSpace(string(out)), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		// no go.mod found; "go list -m" falls back to the synthetic
		// "command-line-arguments" pseudo-module with an empty Dir.
		return "", "", errors.Errorf("no module found for %s: %s", dir, out)
	}
	return parts[0], parts[1], nil
}

func (p *Platform) NodeCmdPath(peer *nwonode.Replica) string {
	return filepath.Join(p.NodeCmdDir(peer), "main.go")
}

func (p *Platform) NodePort(node *nwonode.Replica, portName api.PortName) uint16 {
	peerPorts := p.Context.PortsByPeerID("fsc", node.ID())
	gomega.Expect(peerPorts).NotTo(gomega.BeNil(), "cannot find ports for [%s][%v]", node.ID(), p.Context.PortsByPeerID)
	return peerPorts[portName]
}

func (*Platform) ClientAuthRequired() bool {
	return false
}

func (p *Platform) CACertsBundlePath() string {
	return filepath.Join(p.Context.RootDir(), "fsc", "crypto", "ca-certs.pem")
}

func (p *Platform) NodeLocalTLSDir(peer *nwonode.Peer) string {
	return p.peerLocalCryptoDir(peer, "tls")
}

func (p *Platform) NodeLocalCertPath(node *nwonode.Peer) string {
	return p.LocalMSPIdentityCert(node)
}

func (p *Platform) NodeLocalPrivateKeyPath(node *nwonode.Peer) string {
	return p.LocalMSPPrivateKey(node)
}

func (p *Platform) LocalMSPIdentityCert(peer *nwonode.Peer) string {
	return filepath.Join(
		p.peerLocalCryptoDir(peer, "msp"),
		"signcerts",
		peer.Name+"."+p.Organization(peer.Organization).Domain+"-cert.pem",
	)
}

func (p *Platform) AdminLocalMSPIdentityCert(peer *nwonode.Peer) string {
	return filepath.Join(
		p.userLocalCryptoDir(peer, "Admin", "msp"),
		"signcerts",
		"Admin"+"@"+p.Organization(peer.Organization).Domain+"-cert.pem",
	)
}

func (p *Platform) LocalMSPPrivateKey(peer *nwonode.Peer) string {
	return filepath.Join(
		p.peerLocalCryptoDir(peer, "msp"),
		"keystore",
		"priv_sk",
	)
}

func (p *Platform) AdminLocalMSPPrivateKey(peer *nwonode.Peer) string {
	return filepath.Join(
		p.userLocalCryptoDir(peer, "Admin", "msp"),
		"keystore",
		"priv_sk",
	)
}

func (p *Platform) CryptoPath() string {
	return filepath.Join(p.Context.RootDir(), "fsc", "crypto")
}

func (p *Platform) Organization(orgName string) *nwonode.Organization {
	for _, org := range p.Organizations {
		if org.Name == orgName {
			return org
		}
	}
	return nil
}

func (p *Platform) ConcatenateTLSCACertificates() {
	bundle := &bytes.Buffer{}
	for _, tlsCertPath := range p.listTLSCACertificates() {
		certBytes, err := os.ReadFile(tlsCertPath)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		bundle.Write(certBytes)
	}
	if len(bundle.Bytes()) == 0 {
		return
	}

	err := os.WriteFile(p.CACertsBundlePath(), bundle.Bytes(), 0o660)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
}

func (p *Platform) PeerOrgs() []*nwonode.Organization {
	orgsByName := map[string]*nwonode.Organization{}
	for _, peer := range p.Peers {
		orgsByName[peer.Organization] = p.Organization(peer.Organization)
	}

	var orgs []*nwonode.Organization
	for _, org := range orgsByName {
		orgs = append(orgs, org)
	}
	return orgs
}

func (p *Platform) PeersInOrg(orgName string) []*nwonode.Peer {
	included := map[string]bool{}
	var peers []*nwonode.Peer
	for _, o := range p.Peers {
		if o.Organization == orgName && !included[o.Name] {
			peers = append(peers, o.Peer)
			included[o.Name] = true
		}
	}
	return peers
}

func (p *Platform) PeerAddress(peer *nwonode.Replica, portName api.PortName) string {
	return fmt.Sprintf("%s:%d", p.PeerHost(peer), p.PeerPort(peer, portName))
}

func (p *Platform) PeerHost(peer *nwonode.Replica) string {
	return p.Context.HostByPeerID("fsc", peer.ID())
}

func (*Platform) GetReplicas(peer *nwonode.Peer) []*nwonode.Replica {
	uniqueNames := peer.ReplicaUniqueNames()
	replicas := make([]*nwonode.Replica, len(uniqueNames))
	for i, uniqueName := range uniqueNames {
		replicas[i] = &nwonode.Replica{Peer: peer, UniqueName: uniqueName}
	}
	return replicas
}

func (p *Platform) PeerPort(peer *nwonode.Replica, portName api.PortName) uint16 {
	peerPorts := p.Context.PortsByPeerID("fsc", peer.ID())
	gomega.Expect(peerPorts).NotTo(gomega.BeNil())
	return peerPorts[portName]
}

func (p *Platform) Peer(orgName, peerName string) *nwonode.Peer {
	for _, p := range p.PeersInOrg(orgName) {
		if p.Name == peerName {
			return p
		}
	}
	return nil
}

func (p *Platform) GetSigningIdentity(peer *nwonode.Peer) (view.SerializableSigner, error) {
	return viewserviceclient.NewX509SigningIdentity(p.ClientIdentity(peer))
}

// ClientIdentity returns the certificate and key files the harness signs the view calls to
// peer with: the node's identity, or its admin's when the node's key is in an HSM.
func (p *Platform) ClientIdentity(peer *nwonode.Peer) (cert, key string) {
	if peer.Options.IdentityInHSM() {
		return p.AdminLocalMSPIdentityCert(peer), p.AdminLocalMSPPrivateKey(peer)
	}
	return p.LocalMSPIdentityCert(peer), p.LocalMSPPrivateKey(peer)
}

// IdentityPKCS11 returns the PKCS#11 token that holds the identity keys of the nodes
// fsc.WithIdentityInHSM configures.
func (*Platform) IdentityPKCS11() PKCS11Token {
	lib, pin, label, err := pkcs11.FindPKCS11Lib()
	gomega.Expect(err).ToNot(gomega.HaveOccurred())
	return PKCS11Token{Library: lib, Label: label, Pin: pin}
}

// PKCS11Token is a PKCS#11 library and a token in it.
type PKCS11Token struct {
	Library, Label, Pin string
}

func (p *Platform) GetAdminSigningIdentity(peer *nwonode.Peer) (view.SerializableSigner, error) {
	return viewserviceclient.NewX509SigningIdentity(p.AdminLocalMSPIdentityCert(peer), p.AdminLocalMSPPrivateKey(peer))
}

func (p *Platform) listTLSCACertificates() []string {
	fileName2Path := make(map[string]string)
	gomega.Expect(filepath.Walk(filepath.Join(p.Context.RootDir(), "fsc", "crypto"), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// File starts with "tlsca" and has "-cert.pem" in it
		if strings.HasPrefix(info.Name(), "tlsca") && strings.Contains(info.Name(), "-cert.pem") {
			fileName2Path[info.Name()] = path
		}
		return nil
	})).ToNot(gomega.HaveOccurred())

	var tlsCACertificates []string
	for _, path := range fileName2Path {
		tlsCACertificates = append(tlsCACertificates, path)
	}
	return tlsCACertificates
}

func (p *Platform) peerLocalCryptoDir(peer *nwonode.Peer, cryptoType string) string {
	org := p.Organization(peer.Organization)
	gomega.Expect(org).NotTo(gomega.BeNil())

	return filepath.Join(
		p.Context.RootDir(),
		"fsc",
		"crypto",
		"peerOrganizations",
		org.Domain,
		"peers",
		fmt.Sprintf("%s.%s", peer.Name, org.Domain),
		cryptoType,
	)
}

func (p *Platform) userLocalCryptoDir(peer *nwonode.Peer, user, cryptoMaterialType string) string {
	org := p.Organization(peer.Organization)
	gomega.Expect(org).NotTo(gomega.BeNil())

	return filepath.Join(
		p.Context.RootDir(),
		"fsc",
		"crypto",
		"peerOrganizations",
		org.Domain,
		"users",
		fmt.Sprintf("%s@%s", user, org.Domain),
		cryptoMaterialType,
	)
}

func (p *Platform) nextColor() string {
	color := common.Color(p.colorIndex)
	p.colorIndex++
	return color
}

// PeerPortNames returns the list of ports that need to be reserved for a Peer.
func PeerPortNames() []api.PortName {
	return []api.PortName{ListenPort, P2PPort, WebPort}
}

// postgresLogger writes each line of a Postgres container, as postgrestest.StartPostgres
// forwards it, to w.
type postgresLogger struct{ w io.Writer }

func (l postgresLogger) Debugf(format string, args ...any) {
	_, _ = fmt.Fprintf(l.w, format+"\n", args...)
}

func (l postgresLogger) Errorf(format string, args ...any) {
	_, _ = fmt.Fprintf(l.w, format+"\n", args...)
}
