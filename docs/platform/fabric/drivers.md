# Fabric platform driver architecture

The Fabric platform consists of a [`Fabric API`](../../../platform/fabric) and a
[`Driver API`](../../../platform/fabric/driver). The Fabric API provides a
higher level API to deal with a Fabric network. It is built on top of the Driver
API and its goal is to provide a programming environment that is independent
from the specific underlying Fabric version used. On the other hand, the Driver
API implementation deals with the technicality of a given Fabric version.

## The Fabric driver

The [Fabric driver](../../../internal/fabric/network) works with any Fabric
version from v2 on. A network selects it with `driver: fabric`, the default.
`driver: generic`, its name up to v0.32, fails the node at start. The
[Chaguar platform](../chaguar/README.md) is the other implementation of the
Driver API, selected with `driver: chaguar`.

Both drivers are built into FSC, and the Driver API has no other
implementations: an application cannot register a driver of its own or swap
one of a driver's components. Code outside FSC implements the Driver API only
as test fakes, which it wraps with `fabric.NewNetworkService`, `NewChannel` and
the other `New` functions of the Fabric API.
