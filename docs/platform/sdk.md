# SDK

## Overview

An SDK is a set of services that an FSC node can use to implement its logic. An
SDK is installed in the `main.go` file of a node in the following manner:

```go
func main() {
	n := node.NewFromConfPath("")
	if err := n.InstallSDK(iou.NewSDK(n)); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}

	cli.Execute(n, func() error {
		registry := viewregistry.GetRegistry(n)
		if err := registry.RegisterFactory("init", &views.ApproverInitViewFactory{}); err != nil {
			return err
		}
		if err := registry.RegisterResponder(&views.ApproverView{}, &views.CreateIOUView{}); err != nil {
			return err
		}
		return registry.RegisterResponder(&views.ApproverView{}, &views.UpdateIOUView{})
	})
}
```

`iou` is `integration/fabric/common/iou` and `views` is its `views` subpackage.
Both live in the separate
`github.com/hyperledger-labs/fabric-smart-client/integration` module, so treat
them as an example to copy rather than a package to import. `node` is the node
runtime, `cli` its command line (`node/cli`), and `viewregistry` is
`platform/view/services/view`.

In this example the services included in the `iou.SDK` can be used by

- the views of the node, i.e. `ApproverView`, `ApproverInitViewFactory`
- other services

The services contained in an SDK depend on other services defined in other SDKs.
Hence, each SDK is built on top of other SDKs. As a result, installing and
starting an SDK will install and instantiate the whole chain up to the root, so
a node does not need to install multiple SDKs.

## Base SDKs

This project provides the following SDKs as a base:

- **View SDK:**
  - Config service
  - View registry
  - Communication with other FSC nodes
  - Identity resolution
  - Signers and verifiers
  - KVS
  - Logging
  - Metrics
  - Event publisher/subscriber
- **Fabric SDK:** Built on top of ViewSDK, it adds the following functionality:
  - Config service for Fabric
  - Network provider for connection to the Fabric network
  - Finality handlers
  - Identity providers
  - Endorser transaction handling
  - Vault, which views get with `state.GetVault` or `state.GetVaultForChannel`

## Developing new SDKs

If new functionality is needed for the purposes of an application, this can be
added with the definition of a new SDK that builds on top of the SDK(s) that
contain the services we depend on.

Hence, by defining a new SDK, we achieve the following goals:

- Leverage services provided by other SDKs by combining them and using them as a
  base
- Define new services that will be used by our views
- Overwrite existing services and modify the behavior of the base SDKs
- Register further drivers, handlers, etc.
- Registering new or existing services to the Service Provider to make them
  available to the views

A new SDK is a module (`driver.Module` of `platform/view/driver`) on top of the
SDK it builds on. The structure, based on `integration/fabric/runtimeconfig/sdk.go`:

```go
package myapp

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
	"github.com/hyperledger-labs/fabric-smart-client/platform/fabric/core"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk/dig"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services"
)

// Service is a service of myapp that its views use.
type Service interface {
	Do() error
}

type service struct{}

func (*service) Do() error { return nil }

func newService() Service { return &service{} }

// SDK is the Fabric SDK with Module on top. nwo generates a node's main from this
// type and its NewSDK function.
type SDK struct {
	sdk.SDK
}

func NewSDK(registry services.Registry) *SDK {
	return &SDK{SDK: sdk.Wrap(fabricsdk.NewSDK(registry), &Module{})}
}

type Module struct{}

// Install provides the services of myapp, and decorates those of the modules below to
// change their behavior. It never invokes.
func (*Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Provide(newService)
}

// Optional: Init registers services, new or from a module below, so that views can get them.
func (*Module) Init(c *dig.Container) error {
	return errors.Join(
		viewsdk.Register[Service](c),
		// A service of the Fabric module that it does not register: only views that
		// add networks at runtime need it, to call AddNetwork.
		viewsdk.Register[*core.FSNProvider](c),
	)
}

// Optional: Start runs before the Start of the modules below, so before the view
// module opens its listeners. Listen, connect or start goroutines here.
func (*Module) Start(ctx context.Context, c *dig.Container) error {
	return nil
}

// Optional: PostStart runs after every module has started and after the PostStart of
// the modules below, such as the Fabric module's, which starts delivery.
func (*Module) PostStart(ctx context.Context, c *dig.Container) error {
	return nil
}
```

Now the new services can be used from within the views:

```go
func (*MyView) Call(viewCtx view.Context) (any, error) {
	s, err := GetService(viewCtx)
	if err != nil {
		return nil, err
	}
	return nil, s.Do()
}

// GetService returns the Service registered by the SDK.
func GetService(sp services.Provider) (Service, error) {
	s, err := sp.GetService(reflect.TypeFor[Service]())
	if err != nil {
		return nil, err
	}
	service, ok := s.(Service)
	if !ok {
		return nil, errors.Errorf("unexpected service type [%T]", s)
	}
	return service, nil
}
```

`sdk.Compose(registry, mods...)` builds an SDK from a flat list of modules, the
module the others build on first, such as
`sdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{}, &myapp.Module{})`.
Modules install top-down and initialize bottom-up, start top-down and
post-start bottom-up, and stop top-down; [Modules and the
SDK](../dev/architecture.md#modules-and-the-sdk) has the rules for each phase.

For further supported functionality and details on dependency injection, consult
the [`dig` documentation](https://github.com/uber-go/dig).
