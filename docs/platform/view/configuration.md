# View platform configuration

The View platform reads the `logging` and `fsc` sections of the shared FSC
`core.yaml`: node identity, transport, persistence, observability and the
runtime services the View SDK uses. The Fabric platform reads the store keys
`fsc.endorsetx`, `fsc.metadata` and `fsc.envelope`. Every key is listed in the
[node configuration reference](../../configuration.md).

## Related documentation

- [View SDK architecture](view-sdk.md)
- [View runtime security model](security-model.md)
