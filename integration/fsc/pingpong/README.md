# Ping Pong

This tutorial teaches the basics of FSC views: two nodes that exchange messages
over a session. It belongs to the
[programming model](../../../docs/platform/view/programming-model.md) guide.

The goal of this section is to familiarize ourselves with the Fabric Smart
Client basic concepts. At the end of this document, we will gain the following
knowledge:

- What it means for a party to establish a communication channel
- What it means to deploy FSC nodes
- Set up your first FSC environment

But, let us start with the protagonists of our story: Alice and Bob.

## Alice and Bob

Alice and Bob are two parties who know each other and who want to interact to
accomplish a given business task. Alice is the initiator and starts the
interactive protocol by executing a view representing her in the business
process. At some point, Alice needs to send a message to Bob. To do that, Alice
opens a `communication session` to Bob. Alice just needs to know Bob's identity
in order to establish this connection. When Alice's message reaches Bob, Bob
responds by executing a view representing him in the business process. Bob gets
Alice's message, executes his business logic, and can use the very same session
to respond to Alice and the ping-pong can continue until Alice and Bob reach
their goal.

Let us then give a very concrete example of such a ping-pong. The initiator,
Alice, sends a ping to the responder, Bob, and waits for a reply. Bob, the
responder, upon receiving the ping, responds with a pong.

This is view describing Alice's behavior:

```go
package pingpong

import (
  "context"
  "time"

  "github.com/hyperledger-labs/fabric-smart-client/pkg/logging"
  "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
  "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/id"
  view2 "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
  "github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

var logger = logging.MustGetLogger()

const (
  pingMessage     = "ping"
  pongMessage     = "pong"
  finishedMessage = "finished"

  // DefaultRounds is the number of ping/pong rounds run when Params.Rounds is not set.
  DefaultRounds = 3

  // roundTimeout bounds a single round end to end: session lookup (which may have to open a
  // new stream), send, and wait for the peer's answer.
  roundTimeout = 1 * time.Minute
)

// Params is the input of the Initiator view.
type Params struct {
  // Rounds is the number of ping/pong rounds to run; values <= 0 select DefaultRounds.
  Rounds int `json:"rounds,omitempty"`
}

// PingView sends a single ping and waits for the pong over the context's session.
type PingView struct {
  responder view.Identity
}

func (p *PingView) Call(viewCtx view.Context) (any, error) {
  session, err := viewCtx.GetSession(viewCtx.Initiator(), p.responder)
  if err != nil {
    return nil, errors.Wrapf(err, "failed getting session to [%s]", p.responder)
  }

  if err := session.Send(viewCtx.Context(), []byte(pingMessage)); err != nil {
    return nil, errors.Wrapf(err, "failed to send %s", pingMessage)
  }

  ch := session.Receive()
  select {
  case msg, ok := <-ch:
    if !ok {
      return nil, errors.Errorf("session [%s] closed while waiting for %s", session.Info().ID, pongMessage)
    }
    if msg.Status == view.ERROR {
      return nil, errors.New(string(msg.Payload))
    }
    if m := string(msg.Payload); m != pongMessage {
      return nil, errors.Errorf("expected %s, got %s", pongMessage, m)
    }
  case <-viewCtx.Context().Done():
    return nil, errors.Wrapf(viewCtx.Context().Err(), "no %s received in time", pongMessage)
  }

  return nil, nil
}

// runRound runs v in a context of its own, bounded by roundTimeout and cancelled as soon as the
// round is over, so that a stale round's cancellation can never affect a later one that happens
// to reuse the same cached stream.
func runRound(viewCtx view.Context, v view.View) (any, error) {
  ctx, cancel := context.WithTimeout(viewCtx.Context(), roundTimeout)
  defer cancel()

  return view2.WrapContext(ctx, viewCtx).RunView(v)
}

func ping(viewCtx view.Context, responder view.Identity) (any, error) {
  return runRound(viewCtx, &PingView{responder: responder})
}

// Initiator runs Rounds (or DefaultRounds, if Rounds is unset) ping/pong rounds against the
// responder identity, then tells the responder the protocol is over.
type Initiator struct {
  Params
}

func (p *Initiator) Call(viewCtx view.Context) (any, error) {
  identityProvider, err := id.GetProvider(viewCtx)
  if err != nil {
    return nil, errors.Wrap(err, "failed getting identity provider")
  }
  responder := identityProvider.Identity("responder")

  rounds := p.rounds()
  for round := range rounds {
    if _, err := ping(viewCtx, responder); err != nil {
      return nil, errors.Wrapf(err, "ping round [%d/%d] failed", round+1, rounds)
    }
  }
  // Tell the responder the protocol is over (omitted here, see FinishedView)

  return "OK", nil
}

func (p *Initiator) rounds() int {
  if p.Rounds <= 0 {
    return DefaultRounds
  }
  return p.Rounds
}
```

Let us go through the main steps:

- **Retrieve responder identity**: The initiator should send a ping to the
  responder. The first step is therefore to retrieve the responder's identity.
  This can be done by using the identity service. If you are asking yourself:
  Where is the responder's identity defined? It is in the initiator's
  configuration file. More information in this
  [section](#fsc-nodes-configuration-file).
- **Run `Rounds` ping/pong rounds**: `Initiator.Call` loops `Rounds` times
  (`DefaultRounds`, i.e. 3, if unset), running a `PingView` in each round. Each
  round gets its own context, bounded by `roundTimeout` and canceled as soon as
  the round is over. This matters because sessions (and, underneath, the
  streams/sub-connections that back them) are cached and reused across rounds:
  deriving each round's context from the caller's context and canceling it at
  the end of the round would otherwise tear down a stream that a later round
  still needs.
- **Open a session to the responder**: Inside `PingView.Call`, with the
  responder's identity, the initiator opens a session. The context allows the
  initiator to do that.
- **Send a ping**: Using the established session, the sender sends her ping.
- **Wait for the pong**: At this point, the initiator waits for the reply. The
  round's context is done if no message comes in `roundTimeout`. If a reply
  comes, the initiator checks that it contains a pong. If this is not the case,
  the view returns an error.
- **Signal the end of the protocol**: Once all rounds are done, the initiator
  runs a `FinishedView` (not shown above) that sends a `finished` message, so
  the responder knows to stop waiting for another ping instead of timing out.

Let us now look at the view describing the view of the responder:

```go
package pingpong

import (
  "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
  "github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// PongView waits for a single message and, depending on what it is, either answers with a pong
// (and reports it as having handled a ping) or reports that the protocol is over. It returns the
// message it handled, leaving the decision on whether to keep going to the caller.
type PongView struct {
  session view.Session
}

func (p *PongView) Call(viewCtx view.Context) (any, error) {
  ch := p.session.Receive()

  var payload []byte
  select {
  case msg, ok := <-ch:
    if !ok {
      return nil, errors.Errorf("session [%s] closed while waiting for the next message", p.session.Info().ID)
    }
    if msg.Status == view.ERROR {
      return nil, errors.Errorf("initiator failed: %s", string(msg.Payload))
    }
    payload = msg.Payload
  case <-viewCtx.Context().Done():
    return nil, errors.Wrap(viewCtx.Context().Err(), "no message received in time")
  }

  switch m := string(payload); m {
  case pingMessage:
    if err := p.session.Send(viewCtx.Context(), []byte(pongMessage)); err != nil {
      return nil, errors.Wrapf(err, "failed to send %s", pongMessage)
    }
    return m, nil
  case finishedMessage:
    return m, nil
  default:
    sendErr := p.session.SendError(viewCtx.Context(), []byte("expected ping or finished, got "+m))
    return nil, errors.Join(errors.Errorf("expected %s or %s, got %s", pingMessage, finishedMessage, m), sendErr)
  }
}

// Responder answers pings with pongs until the initiator signals that the protocol is over.
type Responder struct{}

func (p *Responder) Call(viewCtx view.Context) (any, error) {
  session := viewCtx.Session()
  if session == nil {
    return nil, errors.New("no default session, the responder must be invoked by an initiator")
  }

  for round := 0; ; round++ {
    m, err := pong(viewCtx, session)
    if err != nil {
      return nil, errors.Wrapf(err, "pong round [%d] failed", round+1)
    }
    if m == finishedMessage {
      return "OK", nil
    }
  }
}
```

These are the main steps carried out by the responder:

- **Retrieve the session opened by the initiator**: The responder expects to be
  invoked upon the reception of a message transmitted using a session. The
  responder can access his endpoint of this session via the context.
- **Loop until the initiator signals the end of the protocol**: `Responder.Call`
  keeps running `PongView` rounds (each bounded by its own `roundTimeout`, via
  the same `runRound` helper used by the initiator) until one of them reports
  the `finished` message, mirroring the initiator's round structure.
- **Read the message from the initiator**: Inside `PongView.Call`, the responder
  reads the next message from the session.
- **Respond with a pong if a ping is received, report completion if finished, an
  error otherwise**: If the received message is a ping, the responder replies
  with a pong and reports it handled a ping, so the caller keeps looping. If it
  is `finished`, it reports that value so the caller stops looping. Otherwise,
  the responder replies with an error and returns it.

## View management

In the previous section, we have seen an example of a ping-pong between two
parties: an `initiator`, Alice, and a `responder`, Bob. A few questions remained
unanswered there though. Namely:

- How does Alice decide to start the interactive protocol?
- How does Bob know which view to execute when a message from Alice comes?

A way to answer the first question is to imagine Alice connecting to her FSC
node and asking the node to instantiate a given view, to execute it, and return
the generated output.

To do so, we use factories to create new instances of the view to be executed.
Here is the View Factory for the initiator's View.

```go
package pingpong

import (
  "encoding/json"

  "github.com/hyperledger-labs/fabric-smart-client/pkg/utils/errors"
  "github.com/hyperledger-labs/fabric-smart-client/platform/view"
)

// InitiatorViewFactory is the factory of Initiator views
type InitiatorViewFactory struct{}

// NewView returns a new instance of the Initiator view
func (i *InitiatorViewFactory) NewView(in []byte) (view.View, error) {
  initiator := &Initiator{}
  if len(in) > 0 {
    if err := json.Unmarshal(in, &initiator.Params); err != nil {
      return nil, errors.Wrapf(err, "failed unmarshalling input [%s]", string(in))
    }
  }
  return initiator, nil
}
```

The optional input, if any, is unmarshaled into `Initiator.Params`, so a caller
can, for example, run the protocol for a specific number of rounds by passing
`{"rounds": 5}` as input.

To answer the second question, we need a way to tell the FSC node which view to
execute in response to a first message from an incoming session opened by a
remote party.

## Testing

Normally, to run the `Ping Pong` sample, one would have to deploy the Fabric
Smart Client nodes, invoke the view, and so on, by using a bunch of scripts.
This is not the most convenient way to test programmatically an application.

FSC provides an `Integration Test Infrastructure` that allows the developer to:

- Describe the topology of the networks (FSC network, in this case);
- Bootstrap these networks;
- Initiate interactive protocols to complete given business tasks.

To run the test, run `make integration-tests-fsc-pingpong` from the repository
root. The target uses `ginkgo`, which `make install-tools` installs.
The suite also runs a ping pong between an initiator with an ML-DSA identity
(`MLDSATopology`) and an ECDSA responder over websocket.

Let us go step by step.

### Describe the topology of the networks

The `Ping Pong` example induces an FSC network topology with two FSC nodes. One
node for the `initiator` and another node for the `responder`. We can describe
the network topology programmatically as follows (from
[`topology.go`](./topology.go)):

```go
package pingpong

import (
	"github.com/hyperledger-labs/fabric-smart-client/integration"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/api"
	"github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc"
)

func Topology(commType fsc.P2PCommunicationType, replicationOpts *integration.ReplicationOptions) []api.Topology {
	// Create an empty FSC topology
	topology := fsc.NewTopology()
	topology.WebEnabled = true
	topology.P2PCommunicationType = commType

	// Add the initiator fsc node
	topology.AddNodeByName("initiator").
		SetExecutable("github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong/cmd/initiator").
		AddOptions(fsc.WithAlias("alice")).
		AddOptions(replicationOpts.For("initiator")...)
	// Add the responder fsc node
	topology.AddNodeByName("responder").
		SetExecutable("github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong/cmd/responder").
		AddOptions(fsc.WithAlias("bob")).
		AddOptions(replicationOpts.For("responder")...)
	return []api.Topology{topology}
}
```

Before we describe the meaning of the above piece of code, let us stress the
following point that is crucial to keep in mind. One limitation of Go is that it
cannot load code at runtime. This means that all views that a node might use
must be burned inside the FSC node executable (We will solve this problem by
adding support for YAEGI,
[`Issue 19`](https://github.com/hyperledger-labs/fabric-smart-client/issues/19)).

Now, let us go step by step and explain the meaning of the above code. Our goal
is to describe the nodes in the network we want to bootstrap. Each node will
have its own definition. We have two nodes here, the `initiator`, Alice, and the
`responder`, Bob.

- **Create an empty FSC network topology**: We start by creating an empty
  topology to which FSC node definitions will be added. `commType` selects the
  P2P transport (`fsc.WebSocket` or `fsc.LibP2P`), and `replicationOpts` lets a
  test run several replicas of a node.
- **Add the FSC nodes (Executable's Package Path)**: One way to add an FSC node
  to the topology is to use the `AddNodeByName` method. This method creates and
  returns an empty description of an FSC node and assigns it a name. When the
  node description is ready, it can be populated in multiple ways. In the above
  example, both nodes are populated by setting the `Executable's Package Path`.
  Indeed, the method `SetExecutable` allows the developer to specify the package
  path that contains the main go file. Here is the content of the initiator's
  main file, trimmed to the `init` view (the real
  [`cmd/initiator/main.go`](./cmd/initiator/main.go) registers more factories):

```go
package main

import (
	"log"

	"github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong"
	libp2psupport "github.com/hyperledger-labs/fabric-smart-client/integration/nwo/fsc/support/libp2p"
	"github.com/hyperledger-labs/fabric-smart-client/node"
	"github.com/hyperledger-labs/fabric-smart-client/node/cli"
	viewsdk "github.com/hyperledger-labs/fabric-smart-client/platform/view/sdk"
	"github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
)

func main() {
	n, err := node.New("")
	if err != nil {
		log.Fatalf("failed creating node: %v", err)
	}
	if err := n.InstallSDK(viewsdk.Compose(n, &viewsdk.Module{}, libp2psupport.Module{})); err != nil {
		log.Fatalf("failed installing SDK: %v", err)
	}
	cli.Execute(n, func() error {
		// Here, register view factories and responders as needed
		registry, err := view.GetRegistry(n)
		if err != nil {
			return err
		}
		if err := registry.RegisterFactory("init", &pingpong.InitiatorViewFactory{}); err != nil {
			return err
		}
		return nil
	})
}
```

- **Add an FSC node without a main file (Executable Synthesizer)**: Instead of
  `SetExecutable`, a node definition can be populated directly with view
  factories and responders, using `RegisterViewFactory` and `RegisterResponder`.
  For example,
  `topology.AddNodeByName("responder").RegisterResponder(&Responder{}, &Initiator{})`.
  Then, at network bootstrap, the integration infrastructure synthesizes the
  node's `main` file on the fly. For such a responder, the output of the
  synthesis looks like this:

```go
package main

import (
	"reflect"

	fscnode "github.com/hyperledger-labs/fabric-smart-client/node"
	fsccli "github.com/hyperledger-labs/fabric-smart-client/node/cli"

	viewregistry "github.com/hyperledger-labs/fabric-smart-client/platform/view/services/view"
	pingpong "github.com/hyperledger-labs/fabric-smart-client/integration/fsc/pingpong"
)

func main() {
	n, err := fscnode.New("")
	if err != nil {
		panic(err)
	}
	fsccli.Execute(n, func() error {
		s, err := n.GetService(reflect.TypeFor[*viewregistry.Registry]())
		if err != nil {
			return err
		}
		registry := s.(*viewregistry.Registry)
		if err := registry.RegisterResponder(&pingpong.Responder{}, &pingpong.Initiator{}); err != nil {
			return err
		}
		return nil
	})
}
```

Modules added with `AddModules` show up as one
`n.InstallSDK(viewsdk.Compose(n, ...))` call before `fsccli.Execute`, and SDKs
added with `AddSDK` as one `n.InstallSDK(...)` call each.

### Bootstrap these networks

Once the topology is ready, the relative networks can be bootstrapped by
creating a new integration test infrastructure.

```go
// Create the integration ii
ii, err := integration.Generate(StartPortWithGeneration(), integration.WithRaceDetection, pingpong.Topology(fsc.WebSocket, integration.NoReplication)...)
Expect(err).NotTo(HaveOccurred())
// Start the integration ii
ii.Start()
```

`StartPortWithGeneration` is defined in
[`pingpong_suite_test.go`](./pingpong_suite_test.go): every suite defines the
start-port helpers it needs, each backed by its own port range in `integration`.
Depending on the specific networks, configuration files, crypto material, and so
on will be generated. Finally, the FSC nodes will be executed in their own
process.

`Generate` writes this material to a fresh temporary directory. The suite also
keeps a checked-in copy for the `ping pong` example [`here`](./testdata/fsc),
which its "loaded artifacts" specs and the node-based specs start from. There,
you will find the following folders

- `crypto` that contains all the crypto material (we use a customized version of
  Fabric's `cryptogen`), and
- `nodes` that contains the FSC nodes' configurations.

### Initiate interactive protocols to complete given business tasks

Now, it is time for Alice to initiate the ping pong. To do so, Alice must
contact her FSC node and ask the node to create a new instance of the `init`
view, and run it. Now, recall that each FSC node exposes a gRPC service, the
`View Service`, to do exactly this. Alice just needs to have a client to connect
to this gRPC service and send the proper command. The Integration Test
Infrastructure takes care of this.

To get the View Service client for Alice, we can do the following:

```go
alice := ii.Client("initiator")
```

We are now ready to put together all components in a BDD test. To make
everything more concrete, let us take an example and see what its BDD test looks
like. For this purpose, the ping-pong example will do the job. This is a trimmed
version of [`pingpong_test.go`](./pingpong_test.go), where `doGenerate` and
`testdataDir` are package-level values:

```go
var _ = Describe("EndToEnd", func() {
	Describe("Network-based Ping pong, generated artifacts", Label(fsc.WebSocket), Ordered, func() {
		s := NewTestSuite(fsc.WebSocket, doGenerate, integration.NoReplication)
		BeforeAll(s.Setup)
		AfterAll(s.TearDown)
		It("pings the responder", func() { s.TestPingPong("initiator") })
	})
})

type TestSuite struct {
	*integration.TestSuite
}

func NewTestSuite(commType fsc.P2PCommunicationType, generate bool, nodeOpts *integration.ReplicationOptions) *TestSuite {
	return &TestSuite{
		TestSuite: integration.NewTestSuite(func() (ii *integration.Infrastructure, err error) {
			topologies := pingpong.Topology(commType, nodeOpts)
			if generate {
				ii, err = integration.Generate(StartPortWithGeneration(), integration.WithRaceDetection, topologies...)
			} else {
				ii, err = integration.Load(0, testdataDir, integration.WithRaceDetection, topologies...)
			}
			if err != nil {
				return nil, err
			}
			ii.DeleteOnStop = false
			return ii, nil
		}),
	}
}

func (s *TestSuite) TestPingPong(clients ...string) {
	for _, clientName := range clients {
		// Initiate a view and check the output
		res, err := s.II.Client(clientName).CallView(context.Background(), "init", nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(common.JSONUnmarshalString(res)).To(BeEquivalentTo("OK"))
	}
}
```

Let us describe what is happening in the above BDD test:

- **Create the integration network**: `integration.NewTestSuite` takes a
  function that creates the integration test infrastructure consisting of all
  networks described by the passed topologies. Each node in each network gets
  one or more network ports starting from initial network port number used to
  construct the integration infrastructure. The `Ordered` container shares one
  network among its specs: `BeforeAll(s.Setup)` creates it before the first spec
  and `AfterAll(s.TearDown)` stops it after the last.
- **Start the integration infrastructure**: `Setup` calls the function above and
  then `Start`. Depending on the specific networks, configuration files, crypto
  material, and so on will be generated. Finally, the nodes will be executed in
  their own process.
- **Get a client for the FSC node labeled `initiator`**: To access an FSC node,
  the test developers can get an instance of the View Service client by the
  node's name, here with `s.II.Client`.
- **Initiate a view and check the output**: With the View Service client in
  hand, the test developers can initiate a view on the given node and get the
  result.

## Deeper dive

There are still questions to answer. Here are some:

- How do I configure an FSC node?
- How does an FSC node know where the other nodes are and who they are (their
  PKs)?
- Where is information stored?

The above questions can be answered by looking at an FSC node's configuration
file.

### FSC node's configuration file

Let's start from the configuration file. Here is the annotated configuration
file used for the `initiator`, Alice, in the node-based and "loaded artifacts"
specs, without its unused `fsc.p2p.opts` section. You can find it
[`here`](testdata/fsc/nodes/initiator.0/core.yaml) too.

```yaml
---
# Logging section
logging:
 # Spec
 spec: grpc=error:libp2p=warn:info
fsc:
  # The FSC id provides a name for this node instance and is used when
  # naming docker resources.
  id: fsc.initiator
  # Identity of this node, used to connect to other nodes
  identity:
    # X.509 certificate used as identity of this node
    cert:
      file: ./../../crypto/peerOrganizations/fsc.example.com/peers/initiator.fsc.example.com/msp/signcerts/initiator.fsc.example.com-cert.pem
    # Private key matching the X.509 certificate
    key:
      file: ./../../crypto/peerOrganizations/fsc.example.com/peers/initiator.fsc.example.com/msp/keystore/priv_sk
  # The remote view API, on the gRPC listener and the web server's HTTP binding.
  view:
    remote:
      enabled: true
      backends: [grpc, web]
      clients:
      - ./../../crypto/peerOrganizations/fsc.example.com/users/Admin@fsc.example.com/msp/signcerts/Admin@fsc.example.com-cert.pem
  # Server-side TLS defaults, inherited field by field by every listener this node owns.
  # A service's own tls: block overrides only the fields it sets.
  tls:
    # Require server-side TLS
    enabled: true
    # X.509 certificate used for TLS server
    cert:
      file: ./../../crypto/peerOrganizations/fsc.example.com/peers/initiator.fsc.example.com/tls/server.crt
    # Private key used for TLS server
    key:
      file: ./../../crypto/peerOrganizations/fsc.example.com/peers/initiator.fsc.example.com/tls/server.key
    # Require client certificates / mutual TLS for inbound connections.
    clientAuthRequired: false
  grpc:
    enabled: true
    # This represents the endpoint to other FSC nodes in the same organization.
    address: 127.0.0.1:21000
    # TLS settings are inherited from fsc.tls above.
  # P2P configuration
  p2p:
    # Type of p2p communication: websocket or libp2p
    type: libp2p
    # Listening address
    listenAddress: /ip4/127.0.0.1/tcp/21001
  persistences:
    default:
      type: memory
  # The Key-Value Store is used to store various information related to the FSC node
  kvs:
    cache:
        # Sets the maximum number of cached items
        size: 200
  # HTML Server configuration for REST calls
  web:
    enabled: true
    # HTTPS server listener address
    address: 0.0.0.0:21002
    # enabled, cert, key and clientAuthRequired:false all come from fsc.tls. Only the
    # client CA pool is set here, which exercises a partial override.
    tls:
      # clientRootCAs without clientAuthRequired means: verify a client certificate if one
      # is offered, but do not demand one.
      clientRootCAs:
        files:
        - ./../../crypto/peerOrganizations/fsc.example.com/peers/initiator.fsc.example.com/tls/ca.crt
  tracing:
    provider: none
    udp:
      address: 127.0.0.1:8125
  metrics:
    # metrics provider: prometheus, none or disabled
    provider: none

  # The endpoint section tells how to reach other FSC node in the network.
  # For each node, the name, the domain, the identity of the node, and its addresses must be specified.
  endpoint:
    resolvers:
    - name: responder
      domain: fsc.example.com
      identity:
        path: ./../../crypto/peerOrganizations/fsc.example.com/peers/responder.fsc.example.com/msp/signcerts/responder.fsc.example.com-cert.pem
      addresses:
        P2P: 127.0.0.1:21004
      aliases:
        - bob
```
