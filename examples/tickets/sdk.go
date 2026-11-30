/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package tickets

import (
	"encoding/pem"
	"os"

	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/api"
	"github.com/hyperledger-labs/fabric-smart-client/examples/tickets/views"
	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	common "github.com/hyperledger-labs/fabric-smart-client/platform/common/sdk/dig"
	fabricx "github.com/hyperledger-labs/fabric-smart-client/platform/fabricx/sdk/dig"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/config"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

// SDK is the fabricx SDK plus the example's REST API and web page, mounted on
// the node's web listener.
type SDK struct {
	common.SDK
}

// NewSDK returns the ticket demo's SDK on top of a fresh fabricx SDK.
func NewSDK(registry services.Registry) *SDK {
	return NewFrom(fabricx.NewSDK(registry))
}

// NewFrom returns the ticket demo's SDK on top of sdk.
func NewFrom(sdk common.SDK) *SDK {
	return &SDK{SDK: sdk}
}

// Install installs the wrapped SDK, then mounts the API, and in demo mode the
// web page, on the node's web listener. It reads:
//
//   - tickets.api.clients: a PEM file with the client certificates of this
//     organization's own systems, the only callers /api accepts;
//   - tickets.promoter: the promoter's node name (default "promoter");
//   - tickets.demo: true enables the web page and the hold parameter.
func (p *SDK) Install() error {
	if err := p.SDK.Install(); err != nil {
		return err
	}
	return p.Container().Invoke(func(ws viewsdk.WebServer, registry services.Registry, mgr *view.Manager, cfg *config.Provider) error {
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

// The demo's own configuration keys; see Install.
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
