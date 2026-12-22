# Channel configuration updates

A Chaguar channel's configuration changes over time, for example when an
organization joins or the orderer endpoints change. An FSC node picks these
changes up with a channel configuration monitor
(`internal/chaguar/channel/config`): it polls the committer's query service
for the latest configuration transaction and, when it finds a newer one, updates
the channel's membership service and ordering service. This applies to Chaguar
networks only.

## Lifecycle

The Chaguar channel provider starts one monitor per channel when it opens the
channel and stops it when the channel is closed. No caller action is needed.
Every monitor of a network shares the network's `configMonitor` settings.

The monitor keeps the last processed configuration in memory only. After a
restart it checks the current configuration and applies it.

## How a change is detected and applied

On start the monitor checks immediately, then once every `pollInterval`. Each
check:

1. calls `GetConfigTransaction` on the query service;
2. compares the reported version, and the config sequence in the envelope's own
   content, with the last processed ones;
3. if either is newer, validates the envelope against the configuration the
   membership service holds, passes the new configuration's consensus type and
   orderers to `Configure` on the ordering service, and installs the new
   configuration in the membership service only if `Configure` succeeds;
4. records the new version and sequence.

An update the ordering service refuses, such as one naming a consensus type
that has no broadcaster, is therefore installed nowhere: both services keep the
configuration in force, and the next check applies the update again. A channel
whose first configuration is refused reports `driver.ErrConfigRejected` until
one is accepted.

The sequence check means a committer that reports a stale version cannot hide a
configuration whose content has advanced. If the sequence cannot be read from
the envelope, the monitor logs a warning and relies on the version alone.

The membership service accepts a configuration only if its sequence is one
higher than the one in force, because it checks the update against the
configuration it replaces. The query service returns only the latest
configuration, so when two or more updates commit between two checks, the
monitor reads the ones in between from the committer's blocks. Every block
records which block holds the configuration in force at that point. The monitor
follows these records back from the newest block and applies the configurations
it finds, oldest first. If the blocks do not yet reach the configuration the
query service reported, the monitor applies the ones it found and the check
fails, to be retried like any other. Configurations newer than the one the query
service reported are left for the check that sees them reported. One check
reads at most 100 missed configurations; a node further behind than that
reports an error and loads the latest configuration when it restarts.

A check that fails (query service unavailable, an empty configuration
transaction, a failed membership or ordering update) is retried with exponential
backoff: the first retry waits `initialRetryDelay`, each later one doubles the
wait up to `maxRetryDelay`, and at most `maxRetries` retries follow the first
attempt. When they are exhausted the monitor logs the error and waits for the
next poll. Closing the channel cancels a pending retry and stops the monitor.

## Configuration

The monitor is configured per network under `fabric.<network>.configMonitor`,
listed with every other key in the
[node configuration reference](../../configuration.md). Every key is optional:

| Key                 | Default | Validation                                      |
| ------------------- | ------- | ----------------------------------------------- |
| `pollInterval`      | `1m`    | must be positive                                |
| `maxRetries`        | `5`     | must be non-negative; `0` disables retries      |
| `initialRetryDelay` | `1s`    | must be positive and not exceed `maxRetryDelay` |
| `maxRetryDelay`     | `5m`    | must be positive                                |

A value that fails validation stops the channel from opening with an error that
names the key, such as `pollInterval must be positive`.

```yaml
fabric:
  mynetwork:
    configMonitor:
      pollInterval: 10s
      maxRetries: 10
      initialRetryDelay: 500ms
      maxRetryDelay: 1m
    channels:
      - name: mychannel
```

The keys can be overridden from the environment like any other key (see
[Overriding configuration keys](../../configuration.md#overriding-configuration-keys)),
for example `CORE_FABRIC_MYNETWORK_CONFIGMONITOR_POLLINTERVAL=30s`.
