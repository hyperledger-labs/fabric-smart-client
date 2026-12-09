/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tickets

import (
	"context"
	"encoding/pem"
	"os"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/api"
	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/viewservice"
)

// Module adds the example's REST API and web page, mounted on the node's web listener. It
// goes on top of the view, Fabric and Chaguar modules.
type Module struct{}

// Install provides nothing; Init mounts the API.
func (*Module) Install(*dig.Container, driver.ConfigService) error { return nil }

// Init mounts the API, and in demo mode the web page, on the node's web listener. It reads:
//
//   - tickets.api.clients: a PEM file with the client certificates of this
//     organization's own systems, the only callers /api accepts;
//   - tickets.promoter: the promoter's node name (default "promoter");
//   - tickets.demo: true enables the web page and the hold parameter.
func (*Module) Init(_ context.Context, c *dig.Container) error {
	return c.Invoke(func(ws viewsdk.WebServer, registry driver.Registry, mgr viewservice.Manager, cfg *config.Provider) error {
		clients, err := readCerts(cfg.GetPath(ClientsKey))
		if err != nil {
			return errors.WithMessagef(err, "failed reading [%s]", ClientsKey)
		}
		promoter := cfg.GetString(views.PromoterKey)
		if promoter == "" {
			promoter = views.PromoterNode
		}
		api.Mount(ws, registry, mgr, api.Config{
			Name:     cfg.ID(),
			Promoter: promoter,
			Clients:  clients,
			Demo:     cfg.GetBool(DemoKey),
		})
		return nil
	})
}

// The demo's own configuration keys; see Init.
const (
	ClientsKey = "tickets.api.clients"
	DemoKey    = "tickets.demo"
)

// readCerts returns the DER bytes of every certificate in a PEM file. No path
// means no trusted clients: /api then answers 403 to every caller.
func readCerts(path string) ([][]byte, error) {
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrapf(err, "failed reading [%s]", path)
	}
	var certs [][]byte
	for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
		if block.Type == "CERTIFICATE" {
			certs = append(certs, block.Bytes)
		}
	}
	if len(certs) == 0 {
		return nil, errors.Errorf("[%s] holds no PEM certificate", path)
	}
	return certs, nil
}
