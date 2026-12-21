# The View SDK

The View SDK is the base runtime platform of FSC. It provides the public
programming contracts used by views and the runtime services that execute them:

- the public View programming API in `platform/view`;
- the public services in `platform/view/services/...`, with the implementation
  applications do not use under `internal/view`;
- the configuration, communication, persistence, and observability services
  required to run FSC views.

This is the architecture of the View SDK:

![The View SDK: a view client calls the gRPC server over gRPC and a web client
the web server over HTTP (REST, WebSocket); both servers start views through the
view manager (viewservice.Manager), which looks up views in the view registry
(viewservice.Registry), resolves parties through the endpoint service
(endpoint.Service) and opens sessions through the comm service, which talks to
remote FSC nodes over P2P. The identity service (id.Service) resolves labels
through the endpoint service and registers signers with the signature service
(sig.Service); the endpoint and signature services keep their data in storage
through the storage drivers. Configuration (config.Service, read from
core.yaml), metrics (metrics.Provider) and tracing (OpenTelemetry) are used by
every service](../../imgs/view-platform.svg)

The pages for each service are listed in the [View platform](README.md)
overview.
