# Graceful shutdown

A node that gets SIGTERM or SIGINT, or whose `Node.Stop` is called, lets running
views finish before it stops its components, and stops them in an order where
none outlives what it uses. `Node.Stop` and `node start` therefore block for up
to `fsc.shutdown.drainTimeout` plus `fsc.shutdown.teardownTimeout`. Replacing a
node's binary one node at a time relies on this; see
[Rolling upgrades](../../../upgrade/rolling-upgrade.md).

## Order

1. The node drains and stops taking new work:
   - `GET /readyz` answers 503 with
     `{"status":"not ready","reason":"draining"}`, so a load balancer takes the
     node out of rotation. `GET /healthz` stays 200.
   - The gRPC health service reports `NOT_SERVING` for every service.
   - The gauge `fsc_shutdown_draining` is 1.
   - A new view-API command is refused (see
     [View-API clients](#view-api-clients)).
   - A first P2P message for a new protocol is refused (see
     [P2P peers](#p2p-peers)).
2. Views already running get up to `fsc.shutdown.drainTimeout` to finish. The
   node logs every 5s how many views still run. A view counts as running from
   the moment `InitiateView` starts it, a view-API command from the moment it is
   admitted, and a responder from the moment its first message is admitted,
   until it returns. Only the view API and P2P refuse new work: a view the
   application starts itself with `InitiateView` during the drain still runs and
   is waited for. Goroutines a view starts itself, such as with
   `viewservice.RunView`, are not waited for.
3. At the timeout, every initiator view still running is cancelled with
   `view.ErrCancelledByShutdown`, and the node waits at most one more second for
   them to return. It does not wait for a view that ignores cancellation. A
   view's context is cancelled only by this step or by its caller, not when the
   view returns, so work a view leaves running keeps its caller's context.
4. The node context is cancelled, which cancels the responders still running,
   and `Stop(ctx)` is called on every SDK in reverse install order, with one
   context that ends at `fsc.shutdown.teardownTimeout`. With the usual
   `viewsdk.Compose(n, &viewsdk.Module{}, &fabricsdk.Module{})` this stops the
   Fabric networks (delivery and committer) first, then the view module's web,
   metrics, gRPC and
   operations servers, then the comm service, then the KVS, then the tracer
   provider, which exports the spans it still holds within five seconds. The
   comm service runs on a context of its own until then, so cancelled
   responders can still send their replies. Each server waits for its in-flight
   handlers until the context ends; the web and metrics listeners first give
   them five seconds before they cancel their contexts, and the gRPC server
   cancels the contexts of its in-flight RPCs at once. Once the context ends,
   the SDKs get one more second to release what they hold; an SDK still
   stopping then is logged and left running.

```mermaid
sequenceDiagram
    accTitle: Graceful shutdown order
    accDescr: On SIGTERM, SIGINT or Node.Stop the node drains: GET /readyz answers 503, gRPC health reports NOT_SERVING, and the view API and P2P refuse new work. Running views get up to fsc.shutdown.drainTimeout to finish. If views are still running at the deadline, the initiator views are cancelled with view.ErrCancelledByShutdown, with one second to return. The node context is cancelled, which cancels the responders, and Stop runs on every SDK in reverse install order; with Compose(view, fabric) that stops the Fabric networks first, then the web, metrics, gRPC and operations servers, the comm service, the KVS and the tracer provider, until fsc.shutdown.teardownTimeout, with one more second of grace.
    participant N as Node
    participant I as View API and P2P
    participant R as Running views
    participant S as SDKs
    N->>I: Drain: /readyz 503, gRPC NOT_SERVING
    I-->>I: Refuse new view-API commands and new protocols
    N->>R: Wait up to fsc.shutdown.drainTimeout
    opt Views still running at the deadline
        N->>R: Cancel initiator views (ErrCancelledByShutdown), 1 s grace
    end
    N->>R: Cancel the node context: responders end
    N->>S: Stop, reverse install order, until fsc.shutdown.teardownTimeout
    Note over S: With Compose(view, fabric): Fabric<br/>networks, then the web,<br/>metrics, gRPC and operations servers,<br/>comm, KVS, tracer
    S-->>N: Stopped, or logged and left running after 1 s more
```

The context passed to `Node.Stop` bounds the whole shutdown. When it is
cancelled, the drain ends at once and the view SDK stops without waiting for
in-flight work: the servers close their listeners, the comm service closes its
host in the background, and the KVS and the tracer provider stop. The Fabric
SDK closes its networks without a context, so a slow close there can use up the
one-second grace before the view SDK runs. `node start` cancels the context on
a second SIGTERM or SIGINT. A second `Node.Stop` call waits for the first to
finish, or until its own context is done.

`Node.Stop` returns the errors the SDKs' `Stop` returned, joined, and an error
that wraps the context's error when the context ended before the SDKs had
stopped. `node start` logs that error as a warning; the exit code stays 0. A
drain that does not finish is logged, not returned.

```yaml
fsc:
  shutdown:
    # How long running views may take to finish. Set it at least as long as the longest view,
    # typically the finality timeout. 0 cancels running initiator views at once, without the
    # one-second grace; unset or negative is 30s.
    drainTimeout: 30s
    # How long the SDKs may take to stop. 0 gives them a context that is already done: they
    # stop without waiting for in-flight work, and Node.Stop waits at most one second for
    # them. Unset or negative is 30s.
    teardownTimeout: 30s
```

## View-API clients

On gRPC and on the HTTP binding ([view-service-http.md](view-service-http.md)):

| Situation                                                  | gRPC                                                            | HTTP `ProcessCommand` | WebSocket `StreamCommand`                       | What to do                                                                                                                     |
| ---------------------------------------------------------- | --------------------------------------------------------------- | --------------------- | ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------ |
| The node drains                                            | `Unavailable` "node is draining"                                | 503                   | close code 1013 (try again later)               | Retry on another replica. The command did not run.                                                                             |
| The node is busy (`fsc.view.remote.maxConcurrentRequests`) | `Unavailable` "node is busy: too many concurrent view requests" | 503                   | close code 1013 (try again later)               | Retry later or on another replica. The command did not run.                                                                    |
| A shutdown cancelled the view                              | `Aborted` "view cancelled by node shutdown"                     | 409                   | close code 1011, the reason naming the shutdown | Check the outcome. The view may have had effects, such as a submitted transaction that still commits; do not retry it blindly. |

The Go client (`platform/view/services/viewservice/client`) reports these as
gRPC status errors on either transport. `status.Code(err)` tells `Unavailable`
from `Aborted`; only the message tells a draining node from a busy one.

## P2P peers

While draining, a node answers a first message for a responder it hosts with the
error `draining: node is draining`, so the initiator fails at once. A message
for a protocol already in progress is still admitted: one whose context ID names
a responder context that a session of the same peer (the same `FromPKID`)
already joined. The per-peer responder and rejection limits still apply.

When an initiator gets `draining:` on a session it opened, its comm layer
retires its cached WebSocket connections to that peer. Sessions already open on
them keep working; the next session to that peer dials a new connection, which a
load balancer can route to another replica.

## Replicas behind a load balancer

Configure the balancer's health check on `GET /readyz` of the `fsc.web`
listener. A draining replica turns unready at once, so new connections go to the
other replicas, while its open connections keep serving the protocols they carry
until they finish.

## Kubernetes

Give the pod time for the whole sequence:

```text
terminationGracePeriodSeconds >= preStop sleep + drainTimeout + teardownTimeout + 5s
```

That is 70s with a 5s `preStop` sleep and the default timeouts. The `preStop`
sleep gives the endpoints controller time to take the pod out of the Service
before the node starts refusing work.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: fsc-node
spec:
  template:
    spec:
      terminationGracePeriodSeconds: 70
      containers:
      - name: fsc-node
        image: example/fsc-node:latest
        args: ["node", "start"]
        lifecycle:
          preStop:
            exec:
              command: ["sleep", "5"]
        startupProbe:
          httpGet: {path: /healthz, port: web, scheme: HTTPS}
          failureThreshold: 30
          periodSeconds: 2
        livenessProbe:
          httpGet: {path: /healthz, port: web, scheme: HTTPS}
          periodSeconds: 10
        readinessProbe:
          httpGet: {path: /readyz, port: web, scheme: HTTPS}
          periodSeconds: 2
        ports:
        - {name: web, containerPort: 9000}
        - {name: p2p, containerPort: 9001}
```

With `tls.clientAuthRequired: true` on `fsc.web`, a probe without a client
certificate fails the TLS handshake; use a TCP probe or an exec probe that
presents one.

## SDK authors

`node.Node` drains through the `driver.Drainer` (`platform/view/driver`) it
finds in the node's registry; the view module registers the view manager, which
implements it. A module does not need to implement or pass on anything for the
drain. To release what it started, a module implements `driver.Stopper`.
Modules stop top-down, so what a module uses outlives it. A hand-written SDK
calls the `Stop` of the SDK it embeds last.

An SDK can hold `GET /readyz` at 503 with a readiness gate of its own
(`viewsdk.ReadinessGateEntry`). Such a gate never hides `draining`: the drain
gate is checked first. The gRPC health service ignores these gates and reports
`NOT_SERVING` only while the node drains.
