/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"log"

	"github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong"
	"github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong/fake"
	libp2psupport "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/comm/preamble"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	preamble.RegisterComponent(pingpong.TestComponent, preamble.Range{Min: 1, Max: 2})
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, libp2psupport.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}
	cli.Execute(n, func() error {
		registry, err := viewservice.GetRegistry(n)
		if err != nil {
			return err
		}
		initiatorID := registry.GetIdentifier(&pingpong.Initiator{})
		if err := registry.RegisterResponderWithOptions(&pingpong.Responder{}, initiatorID, viewservice.WithProtocol("pingpong", "ping")); err != nil {
			return err
		}
		if err := registry.RegisterResponder(&pingpong.VersionResponder{}, &pingpong.VersionInitiator{}); err != nil {
			return err
		}
		if err := registry.RegisterResponder(&pingpong.Responder{}, &fake.Initiator{}); err != nil {
			return err
		}
		return nil
	})
}
