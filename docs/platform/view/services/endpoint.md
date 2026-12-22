# Endpoint service

The endpoint service (`platform/view/services/endpoint/service.go`) holds the
nodes a node knows: for each one a _resolver_ with its name, domain,
organization, identity, addresses and aliases. It decides which nodes a node can
open sessions to and which nodes can start a responder on it. This page says
where the resolvers come from, which changes take effect while the node runs and
which need a restart, and what removing a node does to the sessions already open
to it.

Every node has its own resolvers. There is no network-wide membership list:
adding or removing a node means changing every node that talks to it.

![The endpoint service holds the resolver index, in memory, and the binding
store, persistent, which maps an ephemeral identity to a long-term identity.
Read from core.yaml at every start, the own resolver (fsc.id, fsc.grpc.address,
fsc.p2p.listenAddress), fsc.endpoint.resolvers, and the Fabric and Chaguar
networks (endpoint.resolvers, own MSP identities) feed the resolver index, as
does the application at runtime with AddResolver, UpdateResolver and
RemoveResolver. The index answers three consumers: accepting or dialling a
WebSocket TLS connection, by certificate; starting a responder for a first
message, by sender peer ID; and opening a session to a party. Only opening a
session also reads the binding store, for an ephemeral
identity.](../../../imgs/endpoint-resolvers.svg)

## How a node learns about other nodes

A node builds its resolvers on every start from its `core.yaml`:

1. Its own resolver, named after the value of `fsc.id`, with the default
   identity, `fsc.grpc.address` as `View` address and `fsc.p2p.listenAddress`
   as `P2P` address (a `0.0.0.0` host becomes `127.0.0.1`). On websocket, the
   host replaces that `P2P` address with the address it listens on when it
   starts.
2. One resolver for each entry of `fsc.endpoint.resolvers` (see
   [Configuration](../../../configuration.md)). An entry that reuses the name of
   an earlier entry, such as a replica of the same node, adds its identity to the
   earlier resolver instead of a resolver of its own.
3. The `endpoint.resolvers` entries of each Fabric or Chaguar network. An entry
   attaches its MSP identity to the FSC resolver with the same name, so
   endorsements signed with that identity count as that node's. An entry whose
   name has no FSC resolver becomes a resolver of its own, with the entry's
   addresses and aliases.

The resolvers live in memory only and are never stored. The binding store, which
maps identities created at runtime to the long-term identity of their owner, is
separate and persistent (see
[Identity bindings](../security-model.md#identity-bindings)).

The service indexes each resolver by its name, `name.domain`, aliases,
addresses, identity, the public-key ID derived from the identity, and the further
identities registered for it. A lookup by any of these keys finds the resolver.
`IdentityByName` matches the name only, so it suits a name a user typed: an alias
or an address of a node does not match it.

## What the resolvers decide

- **Opening a session**: a view opens a session to a party only if the party
  resolves to a resolver, directly or through the binding store. The session
  goes to the resolver's `P2P` address. A party that does not resolve fails with
  an error wrapping `endpoint.ErrNotFound`.
- **Starting a responder**: the first message of a session names its sender by
  the peer ID the transport authenticated. After the checks for the view, the
  versions and the node's load, which can reject the message with a reason such
  as `unknown_view` or `busy`, the node runs a responder only if that peer ID
  resolves to a resolver. If it does not, and the responder has an authorizer,
  the sender gets the error reply `authorizer_error`. Without an authorizer the
  message is dropped with no reply, the node logs
  `failed resolving caller for context` at error level, and the sender's view
  waits until its own timeout.
- **Accepting a connection** (websocket only): a websocket node accepts a TLS
  connection from a node whose certificate is the identity of one of its
  resolvers, or chains to a CA in `fsc.p2p.opts.websocket.tls.clientRootCAs`.
  As a client it trusts the same certificates, with
  `fsc.p2p.opts.websocket.tls.rootCAs` as the configured CAs. It reads the
  resolvers again for each inbound handshake and each outbound connection. The
  libp2p transport accepts a connection from any node that proves its key; only
  the responder check above applies (see [libp2p](comm/libp2p.md)).

## Changing the resolvers

An operator changes the resolvers by editing `fsc.endpoint.resolvers` and
restarting the node. FSC has no command or REST endpoint that changes them while
the node runs.

An application can change them at runtime through the service, which it gets
with `endpoint.GetService(sp)` from any `view.ServiceProvider`, a view context
included:

| Method           | Effect                                                                                                                 |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `AddResolver`    | Adds a node. If the name matches a resolver, adds the identity and aliases to that resolver and keeps the rest.        |
| `UpdateResolver` | Replaces the addresses of the resolver the name matches and adds new aliases, keeping the rest; else as `AddResolver`. |
| `RemoveResolver` | Removes the resolver a key matches (name, alias, address or identity), with every identity registered for it.          |

`AddResolver` and `UpdateResolver` take the caller's context and an
`endpoint.ResolverSpec` with the name, domain, organization, addresses, aliases
and identity of the node. The service copies what it keeps, so the caller may
change the spec afterwards.

An identity `AddResolver` adds to an existing resolver resolves to that
resolver, but it is not a TLS trust anchor and its peer ID starts no responder.
Use it for further identities of a node, such as its MSP identity, never to give
a node a new certificate (see
[Replacing another node's certificate](#replacing-another-nodes-certificate)).

A runtime change is lost when the node restarts, since the node rebuilds its
resolvers from `core.yaml`. To keep it, make the same change in `core.yaml`.

### Adding a node

`AddResolver` takes effect for the next lookup: views can open sessions to the
new node, and its first messages start responders. On websocket, the node
accepts the new node's certificate at the next handshake, and trusts it when
dialling. The new node must also have a resolver for this node before sessions
work in both directions.

### Removing a node

`RemoveResolver` takes effect for the next lookup and the next connection. It
closes nothing:

- Views can no longer open a session to the removed node, and a first message
  from it no longer starts a responder.
- On websocket, a new connection between the two nodes fails the TLS handshake,
  in either direction. A connection the removed node opened stays open and
  still carries its new sessions; the responder check drops their first
  messages. A connection this node opened carries no new session from the
  removed node, since that needs a connection of its own.
- Sessions already open, and the responders running for them, keep working in
  both directions until they end.
- Identities the binding store binds to the removed node, such as recipient
  identities it proved, stay stored. A lookup of one fails with an error wrapping
  `endpoint.ErrNotFound` that names the binding.

To cut a compromised node off at once, remove its entry from
`fsc.endpoint.resolvers` and from the `endpoint.resolvers` of every Fabric or
Chaguar network on every node that has them, and restart those nodes; a restart
closes every connection and session, so drain first (see
[Shutdown](shutdown.md)). A network entry left in place becomes a resolver of
its own at the restart. On websocket, a node whose certificate chains to a CA in
`clientRootCAs` can still connect after its resolver is removed, so remove that
CA too if it signed the compromised certificate. Its first messages are still
dropped.

Removing a node from FSC does not revoke its Fabric or Chaguar identity:
endorsements and transactions signed with it stay valid until its MSP revokes
it.

### Replacing another node's certificate

`UpdateResolver` keeps the identity, domain and organization of an existing
resolver. To give a node a new certificate at runtime, remove its resolver and
add it again with the new certificate. Identities the binding store binds to the
old certificate no longer resolve, as for a rotated identity (see
[Rotated identities](../security-model.md#rotated-identities)).
