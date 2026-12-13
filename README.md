# truenas-storage-exporter

Prometheus exporter for TrueNAS storage health: SMART self-test log and ZFS pool/dataset
capacity.

One process serves everything on one port. Each collector runs in the background on its own
schedule, and `/metrics` serves the result of its last successful run. A failed run keeps
the previous data and is reported through the exporter's own metrics.

## Metrics

### Self-test collector (`selftest`)

Every `--selftest.interval`, the collector runs `smartctl --scan`, then reads each disk's
self-test log with `smartctl --json -n standby,3 -l selftest <disk>`.

| Metric | Labels | Meaning |
|---|---|---|
| `smartctl_selftest_read_success` | `device` | Whether the last attempt to read the disk's self-test log succeeded. |
| `smartctl_selftest_last_completed_power_on_hours` | `device`, `type` | Power-on hours when the newest self-test of this type completed without error. Absent if none did. |
| `smartctl_selftest_latest_passed` | `device`, `type`, `status` | Whether the newest finished self-test of this type completed without error. `status` is smartctl's text for it. |

- `type` is `short` or `long`. Other test types, and tests still in progress, are ignored.
- A disk in standby isn't woken up and keeps its last values.
- A read failure sets `read_success` to 0 and keeps the last values.
- Disks that disappear from the scan are dropped.
- The age of the last test is meant to be computed in PromQL against smartctl_exporter's live
  power-on hours (`smartctl_device_power_on_seconds`).
- `device` is the kernel name (`sda`, `nvme0`), which can change across reboots. To find the
  physical disk, join with smartctl_exporter's `smartctl_device` on `device`; it carries
  `serial_number` and `model_name`.
- Works with smartctl 7.4 (TrueNAS) and 7.5. See [Supporting a smartctl version](#supporting-a-smartctl-version).

### ZFS collector (`zfs`)

Every `--zfs.interval`, the collector runs `zpool list -Hp -o name,size,alloc,free,frag` and
`zfs list -Hp -t filesystem,volume -o name,type,used,avail,refer,usedbysnapshots,usedbychildren,quota,refquota`.

| Metric | Labels | Meaning |
|---|---|---|
| `zfs_pool_size_bytes` | `pool` | Size of the pool (`zpool list` SIZE). |
| `zfs_pool_allocated_bytes` | `pool` | Space allocated in the pool (ALLOC). |
| `zfs_pool_free_bytes` | `pool` | Space free in the pool (FREE). |
| `zfs_pool_fragmentation_ratio` | `pool` | Fragmentation of the pool's free space, from 0 to 1 (FRAG). |
| `zfs_dataset_used_bytes` | `pool`, `dataset`, `type` | Space used by the dataset, its snapshots and its children. |
| `zfs_dataset_available_bytes` | `pool`, `dataset`, `type` | Space available to the dataset. |
| `zfs_dataset_referenced_bytes` | `pool`, `dataset`, `type` | Data the dataset itself references. |
| `zfs_dataset_used_by_snapshots_bytes` | `pool`, `dataset`, `type` | Space used by the dataset's snapshots. |
| `zfs_dataset_used_by_children_bytes` | `pool`, `dataset`, `type` | Space used by the dataset's children. |
| `zfs_dataset_quota_bytes` | `pool`, `dataset`, `type` | Quota on the dataset, its snapshots and its children. |
| `zfs_dataset_refquota_bytes` | `pool`, `dataset`, `type` | Quota on the data the dataset itself references. |

- Every filesystem and zvol is exported (`type` is `filesystem` or `volume`), including TrueNAS's
  own (`.system`, `ix-apps`, boot environments). Snapshots get no series of their own.
- `dataset` is the full name (`main/backups/host-a`); `pool` is its first component.
- Quota series exist **only for datasets that have one**, so `used / quota` needs no guard.
- A value `zpool` shows as `-` (e.g. a faulted pool) gives no series.
- Destroyed datasets and pools are dropped.
- Two views of pool fill, which can differ a lot:
  - `zfs_pool_allocated_bytes / zfs_pool_size_bytes`: blocks actually written. On raidz both
    include parity.
  - The root dataset's `used / (used + available)` (`dataset` = the pool name): space committed,
    as the TrueNAS UI shows it. It also counts reservations (e.g. a thick-provisioned zvol) that
    aren't written yet, and leaves out the space ZFS keeps in reserve. This is the one that says
    when writes will fail. On a pool holding a 300 GB thick zvol with 66 GB written, it read 63%
    against 36% for `allocated / size`.
- Pool health stays with node-exporter's `node_zfs_zpool_state`.

### Exporter

| Metric | Labels | Meaning |
|---|---|---|
| `truenas_storage_exporter_collector_success` | `collector` | Whether the collector's last run succeeded. |
| `truenas_storage_exporter_collector_last_success_timestamp_seconds` | `collector` | Unix time of the collector's last successful run. |

Both are 0 until a collector's first run succeeds, so a staleness alert
(`time() - …_last_success_timestamp_seconds > …`) needs no special case for a fresh start.

A run fails only when the collector can't read its data source as a whole, such as a failed
`smartctl --scan`. A single unreadable disk only sets its own `read_success` to 0. For `zfs`,
any failure of `zpool list` or `zfs list` (including output it can't parse) fails the run, and
pools and datasets are both kept from the previous one.

The standard `go_*` and `process_*` metrics are exported as well.

## Flags

| Flag | Default | |
|---|---|---|
| `--web.listen-address` | `:9635` | Address to serve `/metrics` on. |
| `--selftest.interval` | `30m` | How often to read the self-test logs. |
| `--zfs.interval` | `2m` | How often to read ZFS pool and dataset capacity. |
| `--version` | | Print the version and exit. |

## Running

The exporter runs the host's own tools, so their versions always match TrueNAS: it runs
`nsenter -t 1 -m -- /usr/sbin/smartctl …` (and `/usr/sbin/zpool`, `/usr/sbin/zfs`) to enter the mount namespace of the host's PID 1. The
container therefore needs to be **privileged** and to share the host's **PID namespace**.
Only fixed commands are run, and each one is killed after a timeout (120 s for smartctl, 10 s
for zpool and zfs).

```yaml
services:
  truenas-storage-exporter:
    image: ghcr.io/lefeverd/truenas-storage-exporter:0.1.0
    privileged: true
    pid: host
    ports:
      - "9635:9635"
    restart: unless-stopped
```

If the container lacks these, every run fails, `collector_success` stays at 0, and the log
shows nsenter's error (`setns(): … Operation not permitted`).

The smartctl version is logged at startup and whenever it changes.

## Development

```
make test     # go test ./...
make lint     # go vet + golangci-lint
make build    # static linux/amd64 binary in build/
make image    # local docker image
```

### Supporting a smartctl version

Tests run over every `internal/selftest/testdata/smartctl-<version>/` folder. To add a version,
capture the self-test logs with it, trimmed to what the parser reads, which also drops serial
numbers and other identifiers:

```
smartctl --json -n standby,3 -l selftest /dev/sda \
  | jq '{smartctl: {exit_status: .smartctl.exit_status}, device: (.device | {name, type, protocol})} + with_entries(select(.key | endswith("self_test_log")))'
```

Then add an `expected.json` with the values each file should give.

The ZFS fixtures (`internal/zfs/testdata/`) are the output of the two commands above, with
user-created dataset names replaced.

## Releasing

`make release` bumps the minor version from the latest `vX.Y.Z` tag and pushes the new tag
(`./release.sh patch|major [--dry-run]` for other bumps). The tag triggers the release workflow:

1. tests;
2. builds and pushes `ghcr.io/lefeverd/truenas-storage-exporter:X.Y.Z` and `:latest`
   (linux/amd64);
3. creates the GitHub release with generated notes.

**After the first release only:** ghcr creates the package as private, and GitHub has no API
to change that. Under the package's settings (Packages → truenas-storage-exporter → Package
settings → Change visibility), make it **public**, so TrueNAS can pull without credentials.
Check with `docker logout ghcr.io; docker pull ghcr.io/lefeverd/truenas-storage-exporter:X.Y.Z`.
