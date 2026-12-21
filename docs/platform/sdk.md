# SDK

## Overview

A node's SDK is the set of services it runs. It is built from modules
(`driver.Module` of `platform/view/driver`), each of which provides services
into a shared `dig` container. `viewsdk.Compose` (`platform/view/sdk`) builds
the SDK from a flat list of modules, the view module first, and the node
installs it in its `main.go`:

```go
func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}

	cli.Execute(n, func() error {
		registry, err := viewservice.GetRegistry(n)
		if err != nil {
			return err
		}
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

`views` is the `views` subpackage of `integration/fabric/common/iou`, in the
separate `github.com/hyperledger-labs/fabric-smart-client/integration` module,
so treat it as an example to copy rather than a package to import. `node` is
the node runtime, `cli` its command line (`node/cli`), `viewservice` is
`platform/view/services/viewservice`, and `fabricsdk` is `platform/fabric/sdk`.

A module does not declare the modules it needs. The caller lists them: the
view module first, then Fabric, then Chaguar, then the application's own. A
module keeps state between the phases, so each SDK gets its own module values.

`viewsdk.Wrap(parent, m)` puts one module on top of an SDK that someone else
built; `Compose(r, a, b)` is `Wrap(Wrap(NewBase(dig.New(), r), a), b)`, so both
run the phases in the same order.

![main.go calls n.InstallSDK with viewsdk.Compose(n, view, fabric, chaguar,
app), which builds the SDK: the base, NewBase(dig.New(), n), wrapped by the view
module (platform/view/sdk), the Fabric module (platform/fabric/sdk), the Chaguar
module (platform/chaguar/sdk) and the application module, each wrapping the one
below it. The node runs Install, Init, Start, PostStart and Stop on every module
that implements it. In Install the modules provide their services into one dig
container, and in Init they look services up in it. The container also holds the
extension groups the view module reads: HostProvidersGroup, PolicyCheckersGroup,
ReadinessGatesGroup, StoreOpenersGroup, DBDriversGroup and
KMSDriversGroup](../imgs/sdk-composition.svg)

## Platform modules

This project provides the following modules:

- **View module** (`platform/view/sdk`):
  - Config service
  - View registry
  - Communication with other FSC nodes
  - Identity resolution
  - Signers and verifiers
  - KVS
  - Logging
  - Metrics
  - Event publisher/subscriber
- **Fabric module** (`platform/fabric/sdk`), on top of the view module:
  - Config service for Fabric
  - Network provider for connection to the Fabric network
  - Finality handlers
  - Identity providers
  - Endorser transaction handling
  - Vault, which views get with `state.GetVault` or `state.GetVaultForChannel`

- **Chaguar module** (`platform/chaguar/sdk`), on top of the Fabric module:
  the Chaguar platform driver and its finality and query services

## Developing a module

An application adds its own services with a module on top of the platform
modules it uses. A module can:

- define new services for its views, built on the services of the modules
  below it
- decorate existing services to change the behavior of the modules below it
- add drivers, handlers or checkers to the extension points of the view module
- register services with the service provider, so that views can get them

The structure, based on `integration/fabric/runtimeconfig/sdk.go`:

```go
package myapp

import (
	"context"

	"go.uber.org/dig"

	"github.com/hyperledger-labs/fabric-smart-client/platform/view/driver"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

// Service is a service of myapp that its views use.
type Service interface {
	Do() error
}

type service struct{}

func (*service) Do() error { return nil }

func newService() Service { return &service{} }

// Module is myapp's module. A node composes it on top of the view and Fabric modules:
// viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{}, &myapp.Module{}).
type Module struct{}

// Install provides the services of myapp, and decorates those of the modules below to
// change their behavior. It never invokes.
func (*Module) Install(c *dig.Container, _ driver.ConfigService) error {
	return c.Provide(newService)
}

// Optional: Init registers services, new or from a module below, so that views can get them.
func (*Module) Init(_ context.Context, c *dig.Container) error {
	return viewsdk.Register[Service](c)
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

// GetService returns the Service registered by the module.
func GetService(sp view.ServiceProvider) (Service, error) {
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

Modules install top-down and initialize bottom-up, start top-down and
post-start bottom-up, and stop top-down; [Modules and the
SDK](../dev/architecture.md#modules-and-the-sdk) has the rules for each phase.
`sdktest.DryRunWiring` (`platform/view/sdk/sdktest`) checks in a unit test
that the modules of a node wire up:

```go
err := sdktest.DryRunWiring(t.Context(), []driver.Module{
	&viewsdk.Module{}, &fabricsdk.Module{}, &myapp.Module{},
})
```

## Extension points

The view module collects these `dig` value groups. A module adds to one in
`Install` by providing the group's entry type, or by providing a value with
`dig.Group` and the group's constant:

| Group constant        | Name                       | Entry type           | Holds                                                     |
| --------------------- | -------------------------- | -------------------- | --------------------------------------------------------- |
| `HostProvidersGroup`  | `fsc-host-providers`       | `HostProviderEntry`  | comm host providers, one per `fsc.p2p.type`               |
| `PolicyCheckersGroup` | `fsc-view-policy-checkers` | `PolicyCheckerEntry` | `viewservice.PolicyChecker`s of the view service          |
| `ReadinessGatesGroup` | `fsc-readiness-gates`      | `ReadinessGateEntry` | readiness gates of `GET /readyz`                          |
| `StoreOpenersGroup`   | `fsc-store-openers`        | `StoreOpenerEntry`   | store openers that `node migrate` calls                   |
| `DBDriversGroup`      | `fsc-db-drivers`           | `DBDriverEntry`      | storage drivers, by the persistence type that names them  |
| `KMSDriversGroup`     | `fsc-kms-drivers`          | `KMSDriverEntry`     | KMS drivers, by the name `fsc.identity.type` gives        |

The constants and entry types are in `platform/view/sdk`. `dig` does not keep
the order of a group, so values in a group must not depend on each other's
order.

The driver groups key their drivers by name: two drivers of one name in
`fsc-db-drivers` or `fsc-kms-drivers` fail the node at startup.

The Fabric module collects two driver groups of its own, under the same rule:
`fabric-platform-drivers`, the platform drivers a network's `driver` key
selects, and `fabric-db-drivers`, the storage drivers of the Fabric stores.
They are not extension points: their entries are types of `internal/`, so only
FSC's Fabric and Chaguar modules provide into them. An application cannot add a
Fabric platform driver (see [Fabric drivers](fabric/drivers.md)), nor a
storage driver for the Fabric stores (see below).

A storage driver in `fsc-db-drivers` serves the view stores only. The Fabric
stores open through the in-tree `memory`, `sqlite` and `postgres` drivers, and
the Fabric module fails `Init` when one of them, or the vault of a network on
the Fabric driver, uses another persistence type.

For further supported functionality and details on dependency injection, consult
the [`dig` documentation](https://github.com/uber-go/dig).
