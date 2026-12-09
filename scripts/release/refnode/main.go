/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Command refnode is the reference FSC binary of the release tooling. It installs the view,
// Fabric and Chaguar modules, so `refnode version --json` reports every FSC store. It is never started.
package main

import (
	"log"

	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}
	cli.Execute(n, nil)
}
