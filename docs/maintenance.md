# Maintenance checklist

## Current checks

- [x] **Go** — Align the core and Caddy modules, both image builders, and CI on Go 1.26.12. Update Caddy's `x/net` dependency to v0.64.0. Verify the core tests, vet and vulnerability scans of all six Linux binaries.
- [x] **ClickHouse upgrade** — Moved from 24.12.6.70 through 25.8.33.6 to [26.3.77.6 LTS](https://github.com/ClickHouse/ClickHouse/releases/tag/v26.3.77.6-lts). The production processor lacks AVX2, which the [newer official Linux images require](https://github.com/ClickHouse/ClickHouse/pull/105019). Compare [security support](https://github.com/ClickHouse/ClickHouse/security/policy) and CPU requirements before the next upgrade.
- [x] **Recovery** — The December 15, 2026 drill verified the NAS copy with SHA-256, restored it in isolation on ClickHouse 24.12.6.70 and checked both retained patches. The table inventory, closed snapshots and archived participant counts matched the source.
- [x] **Season rollover** — Test the two-patch archive plan and interrupted retries. Preserve closed summaries when the source matches have already been pruned.
- [x] **Runbooks** — Read the active patch from the running API and worker. Treat sample configuration as illustrative.
- [x] **Rollover backups** — The key helper requests one backup per successful rollover. The NAS keeps up to two verified generations with private recovery packages. Tested the new transfer and restore path with disposable data.

## Next checks

1. Release the tested core through HomeOps before deploying a web build that needs the new API. Check the deployed version and the [production gates](../ops/prod/README.md).
2. Before the next season rollover, check the last [verified backup](storage-policy.md#backup-and-restore). Compare match, timeline and participant totals separately. After rollover, check both departing patches against closed snapshots, archived guides and the API patch list. Confirm the first automatic production backup reached the NAS.
3. Before the 26.3 support window closes, revisit the host CPU and the [ClickHouse upgrade guide](https://clickhouse.com/docs/guides/oss/update). Test the image on the actual hardware before downtime. Upgrade an isolated copy of both storage paths and compare data and API responses before retiring the originals.
