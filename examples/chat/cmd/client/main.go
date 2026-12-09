/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

// Command client is a chat client node. "client node start" runs it headless, as nwo does;
// "client tui" runs it with the terminal user interface. Both read the node's configuration
// from FSCNODE_CFG_PATH.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/hyperledger-labs/fabric-smart-client/examples/chat/tui"
	"github.com/hyperledger-labs/fabric-smart-client/examples/chat/views"
	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewservice "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "tui" {
		if err := runTUI(); err != nil {
			log.Fatal(err)
		}
		return
	}
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}
	cli.Execute(n, func() error {
		return views.RegisterClient(n, views.NewInbox())
	})
}

// runTUI starts the node, with its logs in client.log next to its configuration, and runs
// the terminal user interface until the user quits.
func runTUI() error {
	dir := os.Getenv("FSCNODE_CFG_PATH")
	if dir == "" {
		return errors.New("set FSCNODE_CFG_PATH to the node's configuration directory")
	}
	logFile, err := os.Create(filepath.Join(dir, "client.log"))
	if err != nil {
		return errors.Wrap(err, "failed creating log file")
	}
	defer func() { _ = logFile.Close() }()
	if err := logging.Init(logging.Config{Writer: logFile}); err != nil {
		return errors.Wrap(err, "failed initializing logging")
	}

	n, err := node.New(dir)
	if err != nil {
		return errors.Wrap(err, "failed loading the node's configuration")
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{})); err != nil {
		return errors.Wrap(err, "failed installing SDK")
	}
	// Also after a failed Start, to release what it started.
	defer func() { _ = n.Stop(context.Background()) }()
	if err := n.Start(context.Background()); err != nil {
		return errors.Wrap(err, "failed starting node")
	}
	inbox := views.NewInbox()
	if err := views.RegisterClient(n, inbox); err != nil {
		return err
	}
	mgr, err := viewservice.GetManager(n)
	if err != nil {
		return err
	}
	return tui.Run(mgr, inbox, n.ID())
}
