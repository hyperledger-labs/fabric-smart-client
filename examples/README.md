# Examples

This module holds FSC demos: applications, and the patterns they build on,
each walking through one use case built with FSC. A demo's dependencies stay in
this module's `go.mod`, out of the root and `integration` modules and out of
everything that depends on them.

Each demo has a directory of its own. That directory holds the demo's
integration suite and a `README.md` that walks through it; its subpackages hold
the views, states and rules, with their unit tests. A demo's suite runs with
`make examples-<name>`, which is short for its integration target,
`make integration-tests-examples-<name>`, and `make unit-tests-examples` runs
the unit tests of every demo.

This module is never released or tagged: it `replace`s the root and
`integration` modules with local paths, so it always builds against the
checked-out tree, not a published version.

## Adding a demo

1. Put the demo in `examples/<name>/`, with its views, states and rules in
   subpackages below it. `make unit-tests-examples` finds their tests by
   itself.
1. Add its port range to `examples/ports.go`.
1. In the `Makefile`, add `examples-<name>` to `INTEGRATION_TARGETS`, set
   `INTEGRATION_DIR_examples-<name> = ../examples/<name>`, and name the network
   it runs on in `EXAMPLE_NETWORK_examples-<name>`: `fabric` for Fabric,
   `fabricx` for Chaguar, `evm` for an EVM network, or nothing for a demo
   without a ledger. CI reads the network from there. A demo that runs on two
   networks has one target per network, split by label, like
   `examples-assettransfer` and `examples-assettransfer-fabricx`.
1. For a demo that people run by hand, add a `cmd/network` that generates its
   network, as
   [Generating a network to run nodes by hand](../docs/dev/integration-tests/authoring.md#generating-a-network-to-run-nodes-by-hand)
   describes.
1. List it below.

## Demos

- [`assettransfer/`](assettransfer/README.md): the secured asset transfer of
  the Fabric samples, as a chaincode driven by FSC views and as views with an
  approver and no business chaincode, on Fabric and Chaguar
  (`make examples-assettransfer`, `make examples-assettransfer-fabricx`).
- [`auction/`](auction/README.md): a sealed-bid auction between an auction
  house and three bidders on Chaguar, with bid hashes on the ledger until the
  house reveals the winner (`make examples-auction`).
- [`chat/`](chat/README.md): a terminal chat without a ledger, a server and
  four clients in two organizations, with organization-only channels and
  direct messages between clients (`make examples-chat`).
- [`evmiou/`](evmiou/README.md): the IOU life cycle on an EVM network, enforced
  by a Solidity contract on Besu instead of a Fabric namespace
  (`make examples-evmiou`).
- [`signedpingpong/`](signedpingpong/README.md): two nodes that sign their
  messages and verify each other's with the identities behind the session,
  without a ledger (`make examples-signedpingpong`).
- [`tickets/`](tickets/README.md): ticket booking on Chaguar between a
  promoter and two resellers, each FSC node serving a REST API and a web page,
  with the ledger deciding when two resellers sell the same seat
  (`make examples-tickets`, `make run-examples-tickets`).
- [`tlog/`](tlog/README.md): a Rekor-style transparency log run by three
  organizations, one log node each, on Chaguar. `tlog/translog` holds the log
  logic shared by nodes and clients, `tlog/views` the FSC views of a log node,
  and `tlog/client` the client that verifies everything a node returns
  (`make examples-tlog`).
- [`trading/`](trading/README.md): producers on Chaguar who find each other
  through a market, negotiate in private, and trade in one atomic swap
  (`make examples-trading`).
