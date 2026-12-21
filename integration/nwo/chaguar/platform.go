/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package chaguar

import (
	"fmt"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"github.com/tedsuo/ifrit/grouper"

	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/arma"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/extensions/scv2"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar/network"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	fabricnetwork "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/network"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
)

var logger = logging.MustGetLogger()

const PlatformName = "chaguar"

type ExtensionFactory func(platform *Platform, registry api.Context, t api.Topology, builder api.Builder) fabricnetwork.Extension

type ExtendedPlatformFactory struct {
	*PlatformFactory
	extensions []ExtensionFactory
}

func (f *ExtendedPlatformFactory) New(registry api.Context, t api.Topology, builder api.Builder) api.Platform {
	p := f.PlatformFactory.New(registry, t, builder)

	for _, ext := range f.extensions {
		p.Network.AddExtension(ext(p, registry, t, builder))
	}

	return p
}

func (f *ExtendedPlatformFactory) WithExtensions(exts ...ExtensionFactory) *ExtendedPlatformFactory {
	return &ExtendedPlatformFactory{
		PlatformFactory: f.PlatformFactory,
		extensions:      append(f.extensions, exts...),
	}
}

func NewPlatformFactory() *ExtendedPlatformFactory {
	return NewChaguarPlatformFactory().WithExtensions(
		func(platform *Platform, _ api.Context, t api.Topology, _ api.Builder) fabricnetwork.Extension {
			topo, ok := t.(*Topology)
			if !ok {
				panic(fmt.Sprintf("expected *chaguar.Topology, got %T", t))
			}
			var cfgs []scv2.CommitterConfig
			for _, c := range topo.AllCommitters() {
				cfgs = append(cfgs, scv2.CommitterConfig{
					SidecarName:  c.Name,
					SidecarOrg:   c.Org,
					SidecarHost:  c.Host,
					SidecarPorts: c.Ports,
					Image:        c.Image,
					EnvVars:      c.EnvVars,
				})
			}
			return scv2.NewExtension(topo.Topology, platform.Network, topo.OrdererEnvVars, cfgs...)
		})
}

func NewChaguarPlatformFactory() *PlatformFactory {
	return &PlatformFactory{}
}

type PlatformFactory struct{}

func (f *PlatformFactory) WithExtensions(exts ...ExtensionFactory) *ExtendedPlatformFactory {
	return &ExtendedPlatformFactory{
		PlatformFactory: f,
		extensions:      exts,
	}
}

func (*PlatformFactory) Name() string {
	return PlatformName
}

func (*PlatformFactory) New(registry api.Context, t api.Topology, builder api.Builder) *Platform {
	topo, ok := t.(*Topology)
	if !ok {
		panic(fmt.Sprintf("expected *chaguar.Topology, got %T", t))
	}

	// create a new Chaguar network
	first := topo.AllCommitters()[0]
	n := network.New(
		registry,
		topo.Topology,
		builder,
		[]fabricnetwork.ChaincodeProcessor{},
		common.UniqueName(),
		first.Org,
		first.Name,
	)
	n.ArmaImage = topo.ArmaImage

	// create the platform
	p := &Platform{
		Network:       n,
		dockerSupport: &fabric.Docker{NetworkID: n.NetworkID},
	}

	return p
}

// GetPlatform returns the Chaguar platform of ii, or nil when ii has none.
func GetPlatform(ii *integration.Infrastructure) *Platform {
	for _, t := range ii.NWO.Platforms {
		if fx, ok := t.(*Platform); ok {
			return fx
		}
	}
	return nil
}

type Platform struct {
	Network       *network.Network
	dockerSupport *fabric.Docker
}

func (p *Platform) Name() string {
	return p.Network.Topology().TopologyName
}

func (p *Platform) Type() string {
	return p.Network.Topology().TopologyType
}

func (p *Platform) GenerateConfigTree() {
	p.Network.GenerateConfigTree()
}

func (p *Platform) GenerateArtifacts() {
	p.Network.GenerateArtifacts()
}

func (p *Platform) Load() {
	p.Network.Load()
}

func (p *Platform) Members() []grouper.Member {
	return p.Network.Members()
}

// StopCommitter stops the services of the committers named names, every committer when
// names is empty, and returns once they have exited; each committer's database and the
// orderer keep running. The test fails if the platform runs no committer.
func (p *Platform) StopCommitter(names ...string) { p.committer().StopCommitter(names...) }

// StartCommitter starts the services of the committers named names, every committer when
// names is empty, stopped by StopCommitter, and returns once they accept connections.
func (p *Platform) StartCommitter(names ...string) { p.committer().StartCommitter(names...) }

// StopOrdererParty stops the role's node of an Arma party, see scv2.Extension.StopOrdererParty.
func (p *Platform) StopOrdererParty(party int, role arma.Role) {
	p.committer().StopOrdererParty(party, role)
}

// StartOrdererParty starts the role's node of an Arma party, stopped by StopOrdererParty,
// see scv2.Extension.StartOrdererParty.
func (p *Platform) StartOrdererParty(party int, role arma.Role) {
	p.committer().StartOrdererParty(party, role)
}

// PauseOrdererParty suspends the role's node of an Arma party, see
// scv2.Extension.PauseOrdererParty.
func (p *Platform) PauseOrdererParty(party int, role arma.Role) {
	p.committer().PauseOrdererParty(party, role)
}

// ResumeOrdererParty resumes the role's node of an Arma party, suspended by
// PauseOrdererParty.
func (p *Platform) ResumeOrdererParty(party int, role arma.Role) {
	p.committer().ResumeOrdererParty(party, role)
}

// ConsenterCommittedSince reports whether the consenter of an Arma party has committed a
// decision since the time since, see scv2.Extension.ConsenterCommittedSince.
func (p *Platform) ConsenterCommittedSince(party int, since time.Time) bool {
	return p.committer().ConsenterCommittedSince(party, since)
}

// DataBlockSource returns the Arma party the sidecar of the committer named name pulls
// blocks from, see scv2.Extension.DataBlockSource.
func (p *Platform) DataBlockSource(name string) int { return p.committer().DataBlockSource(name) }

func (p *Platform) committer() *scv2.Extension {
	for _, ext := range p.Network.Extensions {
		if c, ok := ext.(*scv2.Extension); ok {
			return c
		}
	}
	ginkgo.Fail("Chaguar platform runs no committer")
	return nil
}

func (*Platform) DeleteVault(id string) {
	logger.Warnf("Deleting vault for [%s]", id)
}

func (p *Platform) PostRun(load bool) {
	// set up our docker environment for chaincode containers
	gomega.Expect(p.dockerSupport.Setup()).NotTo(gomega.HaveOccurred())

	// network post run
	p.Network.PostRun(load)
}

func (p *Platform) Cleanup() {
	p.Network.Cleanup()

	// cleanup docker environment
	gomega.Expect(p.dockerSupport.Cleanup()).NotTo(gomega.HaveOccurred())
}
