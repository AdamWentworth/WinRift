# Storage Policy

WinRift keeps raw Riot payloads only while they are useful for active-model iteration. Closed patches are compiled into durable summaries before bulky match, timeline, and event detail is pruned.

The policy is:

1. retain raw and normalized detail for the active patch window;
2. build compact app-facing read models continuously;
3. archive a patch before it leaves the ingestion window;
4. retain historical summaries and the normalized lookup index;
5. prune raw payloads and high-volume timeline detail from closed patches.

## Data Classes

Active raw and normalized data includes:

- `raw_matches`, `raw_timelines`
- `participants`, `participant_matchups`, `participant_performance`
- timeline frames plus item, skill, combat, and objective events
- champion bans and team kill summaries

Current read models include:

- item slots and starting loadouts
- champion role, guide, matchup, skill, ban, signature, and build-variant summaries
- champion-page bundle cache
- win-condition team rows and patch metrics
- summoner identity, profile, champion, recent-match, and build summaries

Historical compact data includes:

- `patch_snapshots`
- `patch_build_metrics`
- `patch_item_timing_metrics`
- `patch_power_curve_metrics`
- `patch_win_condition_metrics`

The normalized participant index remains after raw pruning because archived champion pages, tier lists, profiles, and matchup drilldowns still depend on it. It should be removed only after equivalent durable summaries exist for every app surface.

Operational caches such as frontier state, account aliases, and rank snapshots are regenerable. `riot_request_events` has a one-day TTL.

## Patch Retention

The default window keeps up to two patches within one season. For example, these settings collect 16.24 and 16.23. Check the running worker before a rollover.

```text
COLLECTOR_CURRENT_PATCH=16.24
COLLECTOR_PATCH_RETENTION_COUNT=2
```

The worker stops walking a PUUID's history when it reaches a patch outside that window. Advancing `COLLECTOR_CURRENT_PATCH` changes the ingestion boundary; it does not by itself prove that the departing patch was safely archived.

Keep startup pruning disabled unless the rollover procedure has verified the archive:

```text
COLLECTOR_PRUNE_OLD_PATCHES_ON_START=false
```

The production `riotkey` helper performs bounded, resumable rollover maintenance before moving the patch boundary.

## Archive and Prune

Compile a completed patch and prune its raw detail:

```bash
docker compose run --rm api \
  /winrift-patchctl -action archive -patch 16.9 -platform ALL -queue 420 -retain-days 0
```

To compile first and retain raw rows for an inspection window:

```bash
docker compose run --rm api \
  /winrift-patchctl -action archive -patch 16.9 -platform ALL -queue 420 \
  -retain-days 7 -prune-raw=false
```

Prune the raw rows later:

```bash
docker compose run --rm api \
  /winrift-patchctl -action delete-raw -patch 16.9 -platform ALL -queue 420
```

`platform=ALL` resolves the patch's stored platforms from ClickHouse. Single-platform operations remain available for partial repair.

## Disk Placement

Use local SSD/NVMe storage for active ClickHouse writes. A NAS is better suited to backups and closed-patch exports than to primary database writes.

Production paths are configured rather than embedded in application code:

```text
WINRIFT_CLICKHOUSE_DATA_DIR=/mnt/storage/clickhouse/data
WINRIFT_CLICKHOUSE_HOT_DIR=/mnt/storage/clickhouse/hot
WINRIFT_CLICKHOUSE_LOG_DIR=/mnt/storage/clickhouse/logs
WINRIFT_CLICKHOUSE_BACKUP_DIR=/mnt/storage/clickhouse/backups
```

The private HomeOps deployment workflow refuses to start ClickHouse when its storage mount guard is not satisfied, which prevents database files from silently filling the OS disk.

## ClickHouse Diagnostics

ClickHouse system logs can outgrow application data if left unbounded. Configuration under `ops/clickhouse/`:

- applies a one-day TTL to system log tables;
- lowers `text_log` to warning level;
- disables per-query, view, thread, processor-profile, and high-frequency query-metric logging for the application profile.

These tables contain diagnostics, not Riot match data or WinRift read models. Production cleanup commands live in [Production Operations](../ops/prod/README.md).

## Backup and Restore

### Rollover policy

The production key helper requests a backup only after a successful patch change. It archives departing patches, updates the boundary and captures the database before collection resumes. A background user service then transfers the files and checks them against the source. Key-only updates and repeated checks of the same patch skip capture.

Keep the **two newest verified generations** on the NAS with matching recovery packages in the restricted secrets area. No daily or weekly timer runs. Collection since the last successful backup can be lost in a server failure. A failed transfer preserves the local snapshot and earlier verified generations. A successful transfer frees local staging space.

Budget for the live database and a temporary snapshot on the server, plus room for merges. Allow the NAS to hold a third generation until verification finishes. Staging uses the native ClickHouse backup path under the data directory. The separate local `/backups` mount also shares the storage disk by default.

### Restore drill and manual recovery

Use the private HomeOps WinRift recovery runbook for the exact server setup, protected configuration, retry commands and clean-host recovery. Rehearse after a database upgrade. For manual backups or a recovery drill, follow these steps.

1. Record the running ClickHouse version, storage policies, table counts, retained patches and closed snapshots. Check available space on the server and NAS. For a consistent cut across tables at rollover, pause collection first.
2. Create a [native database backup](https://clickhouse.com/docs/operations/backup) with a unique UTC name. A relative `File` destination resolves under ClickHouse's configured `backups.allowed_path`. Confirm its location before copying files. Wait for `BACKUP_CREATED` in `system.backups`.

   ```sql
   BACKUP DATABASE winrift TO File('winrift-<UTC-timestamp>') ASYNC;
   SELECT id, status, num_files, total_size, error FROM system.backups;
   ```

3. Verify the expected NAS mount, share and destination before writing. Copy the entire backup, including `.backup`, to a new private staging directory. Compare a SHA-256 manifest generated at the source with the NAS files. Publish the directory only after verification. Keep credentials out of the database backup.
4. Start an isolated instance of the same ClickHouse version with empty data and hot directories, the same storage policy and read-only access to the verified backup. Do not mount live data or connect a worker. Run `RESTORE DATABASE winrift FROM File('...')` there and wait for `RESTORED`.
5. Compare the restored table inventory, raw match and timeline coverage, participant rows, closed snapshot totals and guide summaries. Allow for collection after the backup and TTL expiry. During recovery, verify API health and representative cached pages before restarting collection.

A cold filesystem backup requires stopping writes and ClickHouse and copying **both** the main and hot data directories with their storage configuration. The hot directory can contain raw timelines.

For count comparisons, `patch_snapshots.participants` estimates ten players per raw match. A match can lack a timeline or participant rows. Compare the actual `participants FINAL` rows with the source directly and check timeline coverage separately. A restored materialized view can have a different internal backing-table UUID.

## Long-Term Retention

Keep indefinitely:

- closed-patch compact metrics and app-facing summaries;
- the normalized app index until fully replaced by durable summaries;
- patch snapshots;
- win-condition profile data and enough metadata to reproduce each metric.

Keep only for active analysis:

- raw matches and timelines;
- per-frame timeline rows;
- item, skill, combat, and objective event detail;
- raw champion-ban rows.

This preserves patch history and portfolio-relevant analytics without allowing raw payload growth to become the storage strategy.
