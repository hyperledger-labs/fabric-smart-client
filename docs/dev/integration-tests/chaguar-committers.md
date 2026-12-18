# Chaguar committers in integration tests

The Chaguar integration tests use the
[committer-test-node](https://github.com/Chaguar/committer/pkgs/container/committer-test-node)
container image. From it nwo starts:

- a mock ordering service in a container of its own, reached as
  `orderer.localhost`;
- a [committer](https://github.com/Chaguar/committer) for every
  organization with a peer, named `CommitterName(org)` (`Org1_committer_0`),
  each in a container of its own with its own Postgres.

Each FSC node uses its own organization's committers, or the first committer
when its organization has none. The first organization's committer is the
network's default, which nwo uses to deploy namespaces; startup waits until
every committer lists them.

The containers resolve `orderer.localhost` through Docker's DNS, and the FSC
nodes on the host resolve it to loopback through the system resolver. On Linux
that needs systemd-resolved or nss-myhostname, as on most desktop distributions
and GitHub runners.

## Committer container configuration

The committers are configured through the `nwochaguar.Topology` returned by
`NewTopology()`, `NewDefaultTopology()`, or `NewTopologyWithName()`. Every
option has a default, so a standard test needs none of them.

### Settings for every committer

| Method                                | Default                                                                    | Description                                                                                                                                                |
| ------------------------------------- | -------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `WithCommitterImage(image string)`    | `ghcr.io/chaguar/committer-test-node:1.0.9` (`scv2.DefaultCommitterImage`) | Docker image for every committer container and the mock orderer container.                                                                                 |
| `WithCommitterEnv(key, value string)` | _(see below)_                                                              | Set an environment variable of every committer container; an empty value removes a default.                                                                |
| `WithOrdererEnv(key, value string)`   | _(see below)_                                                              | Set an environment variable of the mock orderer container, such as `SC_ORDERER_BLOCK_SIZE`; an empty value removes a default.                              |
| `WithArmaOrderer()`                   | _(mock orderer)_                                                           | Order through an Arma ordering service of four parties in place of the mock orderer; the topology keeps its four orderers, which stand in for the parties. |
| `WithArmaImage(image string)`         | `ghcr.io/chaguar/orderer-test-node:1.0.13` (`scv2.DefaultArmaImage`)       | Docker image of the Arma container; turns Arma on.                                                                                                         |

### Adding committers

`AddCommitter(org string, opts ...CommitterOption)` adds a committer to `org`,
such as a second one in an organization:

| Option                       | Default                         | Description                                                                                         |
| ---------------------------- | ------------------------------- | --------------------------------------------------------------------------------------------------- |
| `WithName(name string)`      | next free `<org>_committer_<n>` | Peer name for the committer's sidecar identity in the Fabric network.                               |
| `WithHost(host string)`      | _(unset)_                       | Extra host name in the committer's TLS certificate; FSC nodes reach every committer at `127.0.0.1`. |
| `WithPorts(ports api.Ports)` | _(auto)_                        | Pre-allocated ports; leave nil to let the test framework allocate them.                             |
| `WithImage(image string)`    | the topology's                  | Docker image for this committer's container.                                                        |
| `WithEnv(key, value string)` | the topology's                  | Override or add an environment variable of this committer's container.                              |

Default environment variables set by the test framework; `SC_ORDERER_*` is read
by the orderer container, the rest by the committer containers. The orderer
takes its whole configuration from these variables: `SC_ORDERER_YAML` replaces
the image's `mock-orderer.yaml` and carries the list of consenters, which a
single variable cannot set item by item. Without `SC_ORDERER_GENESIS_BLOCK_PATH`
the orderer starts from a default config block instead of the channel's, and
without `SC_ORDERER_SEND_GENESIS_BLOCK` it does not deliver block 0.

| Variable                                   | Default value                         |
| ------------------------------------------ | ------------------------------------- |
| `SC_SIDECAR_LOGGING_LOGSPEC`               | `info:grpc=error`                     |
| `SC_QUERY_LOGGING_LOGSPEC`                 | `info:grpc=error`                     |
| `SC_COORDINATOR_LOGGING_LOGSPEC`           | `info:grpc=error`                     |
| `SC_ORDERER_LOGGING_LOGSPEC`               | `info:grpc=error`                     |
| `SC_VC_LOGGING_LOGSPEC`                    | `info:grpc=error`                     |
| `SC_VERIFIER_LOGGING_LOGSPEC`              | `info:grpc=error`                     |
| `SC_ORDERER_LOGGING_FORMAT`                | _(nwo's own line format)_             |
| `SC_ORDERER_BLOCK_SIZE`                    | `1`                                   |
| `SC_ORDERER_BLOCK_TIMEOUT`                 | `30s`                                 |
| `SC_ORDERER_OUT_BLOCK_CAPACITY`            | `100000`                              |
| `SC_ORDERER_SEND_GENESIS_BLOCK`            | `true`                                |
| `SC_ORDERER_GENESIS_BLOCK_PATH`            | `/root/artifacts/config-block.pb.bin` |
| `SC_ORDERER_YAML`                          | _(the consenter of each orderer)_     |
| `SC_SIDECAR_ORDERER_SIGNED_ENVELOPES`      | `true`                                |
| `SC_SIDECAR_SERVER_MAX_CONCURRENT_STREAMS` | `0`                                   |
| `SC_QUERY_SERVER_MAX_CONCURRENT_STREAMS`   | `0`                                   |
| Endpoints and MSP dirs                     | _(derived from network)_              |

### Example

```go
chaguarTopo := nwochaguar.NewDefaultTopology()
chaguarTopo.AddOrganizationsByName("Org1", "Org2") // runs Org1_committer_0 and Org2_committer_0

// run the image that `make build-image-test-node` builds in a Chaguar committer
// checkout
chaguarTopo.WithCommitterImage("docker.io/lfdtchaguar/committer-test-node:latest")

// increase the orderer's block size and turn on its debug logging
chaguarTopo.
    WithOrdererEnv("SC_ORDERER_BLOCK_SIZE", "10").
    WithOrdererEnv("SC_ORDERER_LOGGING_LOGSPEC", "debug")

// remove a default committer env var entirely, on every committer
chaguarTopo.WithCommitterEnv("SC_VC_LOGGING_LOGSPEC", "")

// add a second committer to Org1, Org1_committer_1, and a third one named and logging at debug
chaguarTopo.AddCommitter("Org1")
chaguarTopo.AddCommitter("Org1", nwochaguar.WithName("audit"), nwochaguar.WithEnv("SC_SIDECAR_LOGGING_LOGSPEC", "debug"))
```

## Example: a simple Chaguar network topology

The example below defines a simple Chaguar network with two organizations
(`Org1` and `Org2`) and two FSC application nodes (`alice` and `bob`).

In this setup:

- `alice` acts as the endorser for the `iou` namespace.
- The namespace creation policy is controlled by Org1.

```go
import (
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fabric/topology"
	nwochaguar "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/chaguar"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
	chaguarsdk "github.com/hyperledger-labs/fabric-smart-client/platform/chaguar/sdk"
	fabricsdk "github.com/hyperledger-labs/fabric-smart-client/platform/fabric/sdk"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
)

func Topology() []api.Topology {
	chaguarTopo := nwochaguar.NewDefaultTopology()
	chaguarTopo.AddOrganizationsByName("Org1", "Org2")
	// set the namespace creation policy to Org1
	chaguarTopo.SetNamespaceApproverOrgs("Org1")
	// define a namespace named "iou" with Org1 as endorser
	chaguarTopo.AddNamespace("iou", topology.Unanimity("Org1"))

	fscTopo := fsc.NewTopology()
	fscTopo.AddNodeByName("alice").
		AddOptions(fabric.WithOrganization("Org1")) // Org1 endorses the iou namespace
	// register alice's views with RegisterResponder and RegisterViewFactory ...
	fscTopo.AddNodeByName("bob").
		AddOptions(fabric.WithOrganization("Org2"))
	// register bob's views ...

	// install the view, Fabric and Chaguar modules on every node
	fscTopo.AddModules(&viewsdk.Module{}, &fabricsdk.Module{}, &chaguarsdk.Module{})

	return []api.Topology{chaguarTopo, fscTopo}
}
```

More examples are in [`integration/chaguar/`](../../../integration/chaguar/).
How an application node uses several committers at runtime is described in
[Several committers](../../platform/chaguar/README.md#several-committers).
