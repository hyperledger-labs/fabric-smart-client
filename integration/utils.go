/*
Copyright IBM Corp All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package integration

import (
	"time"

	"github.com/onsi/gomega"

	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/storage/driver/sql/postgres/postgrestest"
)

var NoReplication = &ReplicationOptions{}

// ReplicationOptions configures, per FSC node name, how many replicas the node runs and
// where it stores its data.
type ReplicationOptions struct {
	ReplicationFactors map[string]int
	// SQLConfigs puts the default persistence of a node on Postgres; nodes not listed use SQLite.
	SQLConfigs map[string]*postgrestest.ContainerConfig
	// NodeOptions are applied after the persistence options, so they can refine them, for
	// example with fabric.WithTablePrefix.
	NodeOptions map[string][]node.Option
}

// For returns the options of the FSC node name.
func (o *ReplicationOptions) For(name string) []node.Option {
	opts := make([]node.Option, 0, 3+len(o.NodeOptions[name]))
	if f := o.ReplicationFactors[name]; f > 0 {
		opts = append(opts, fsc.WithReplicationFactor(f))
	}
	if sqlConfig, ok := o.SQLConfigs[name]; ok {
		opts = append(opts,
			fabric.WithDefaultPostgresPersistence(sqlConfig),
		)
	} else {
		opts = append(opts,
			fabric.WithDefaultSqlitePersistence(),
		)
	}
	return append(opts, o.NodeOptions[name]...)
}

func NewTestSuite(generator func() (*Infrastructure, error)) *TestSuite {
	return &TestSuite{
		generator: generator,
	}
}

type TestSuite struct {
	generator func() (*Infrastructure, error)

	II *Infrastructure
}

func (s *TestSuite) TearDown() {
	s.II.Stop()
}

func (s *TestSuite) Setup() {
	// Create the integration ii
	ii, err := s.generator()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	s.II = ii
	// Start the integration ii
	ii.Start()
	// Sleep for a while to allow the networks to be ready
	time.Sleep(3 * time.Second)
}
