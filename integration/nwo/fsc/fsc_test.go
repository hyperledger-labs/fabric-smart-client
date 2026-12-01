/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package fsc

import (
	"bytes"
	"context"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	nwocontext "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/common/context"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/fake"
	another_fake "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/fake/another"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/node"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/foo/initiator"
	testdatainitiator "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/initiator"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/testdata/responder"
)

type DummySDK struct{}

func NewDummySDK() *DummySDK {
	return &DummySDK{}
}

func (*DummySDK) Install() error {
	panic("implement me")
}

func (*DummySDK) Start(_ context.Context) error {
	panic("implement me")
}

var _ = Describe("EndToEnd", func() {
	Describe("generate main", func() {
		It("should not fail", func() {
			p := NewPlatform(nwocontext.New("", 0, nil), NewTopology(), nil)

			n := node.NewNode("test")
			n.AddSDK(&DummySDK{})
			n.AddSDK(&fake.SDK{})
			n.AddSDK(&another_fake.SDK{})
			n.RegisterViewFactory("initiator", &testdatainitiator.Factory{})
			n.RegisterViewFactory("initiator", &initiator.Factory{})
			n.RegisterViewFactory("responder", &responder.Factory{})
			n.RegisterViewFactory("initiator2", &testdatainitiator.Factory{})
			n.RegisterResponder(&responder.Responder{}, &testdatainitiator.Initiator{})
			n.RegisterProtocolResponder(&responder.Responder{}, &testdatainitiator.ProtocolInitiator{})
			buf := bytes.NewBuffer(nil)
			p.GenerateCmd(buf, node.NewReplica(&node.Peer{
				Name:         "initiator",
				Organization: "fsc",
				Node:         n,
			}, "initiator.0"))

			ExpectedMainOne, err := os.ReadFile("./testdata/main/main.go.output")
			Expect(err).ToNot(HaveOccurred())
			Expect(buf.String()).To(BeEquivalentTo(string(ExpectedMainOne)))
			// Expect(os.WriteFile("./testdata/main/main.go.output", buf.Bytes(), 0777)).ToNot(HaveOccurred())
		})

		It("should not fail from template", func() {
			p := NewPlatform(nwocontext.New("", 0, nil), NewTopology(), nil)

			template := node.NewNode("test")
			template.RegisterViewFactory("initiator", &testdatainitiator.Factory{})
			template.RegisterViewFactory("initiator", &initiator.Factory{})
			template.RegisterViewFactory("responder", &responder.Factory{})
			template.RegisterViewFactory("initiator2", &testdatainitiator.Factory{})
			template.RegisterResponder(&responder.Responder{}, &testdatainitiator.Initiator{})
			template.RegisterProtocolResponder(&responder.Responder{}, &testdatainitiator.ProtocolInitiator{})

			n := node.NewNodeFromTemplate("test", template)
			n.AddSDK(&DummySDK{})
			n.AddSDK(&fake.SDK{})
			n.AddSDK(&another_fake.SDK{})

			buf := bytes.NewBuffer(nil)
			p.GenerateCmd(buf, node.NewReplica(&node.Peer{
				Name:         "initiator",
				Organization: "fsc",
				Node:         n,
			}, "initiator.0"))

			ExpectedMainOne, err := os.ReadFile("./testdata/main/main.go.output")
			Expect(err).ToNot(HaveOccurred())
			Expect(buf.String()).To(BeEquivalentTo(string(ExpectedMainOne)))
			// Expect(os.WriteFile("./testdata/main/main.go.output", buf.Bytes(), 0777)).ToNot(HaveOccurred())
		})
	})
})
