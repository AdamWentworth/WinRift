# Collector Runbook

This runbook covers collection, patch rollover, and failure recovery. Configuration defaults live in [`.env.example`](../.env.example); production-only paths and deployment values live in [`ops/prod/winrift.env.example`](../ops/prod/winrift.env.example). Those files are authoritative for environment keys.

For server deployment and rollback, see [Production Operations](../ops/prod/README.md). For retention behavior, see [Storage Policy](storage-policy.md).

## Local Startup

Start ClickHouse, the API, and the development web app:

```bash
make up
```

Run the worker only when collection is intentional:

```bash
make up-worker
make logs-worker
```

The worker is profile-gated so ordinary UI development cannot silently consume Riot API budget. Pause it without stopping the API or ClickHouse:

```bash
make stop-worker
```

## Seed Collection

In development, seed a Riot ID through the API:

```bash
curl -X POST http://localhost:8000/api/dev/collector/seed \
  -H "Content-Type: application/json" \
  -d '{
    "riotIds": [{"gameName": "Example", "tagLine": "NA1", "platform": "NA1"}],
    "matchCount": 5,
    "maxRequests": 20
  }'
```

This resolves the account, inserts it into `collector_frontier`, collects a bounded batch, and adds discovered match participants back to the frontier. Use `"frontierOnly": true` to enqueue the seed without collecting immediately.

Worker startup can also read `COLLECTOR_SEED_RIOT_IDS`, `COLLECTOR_SEED_PUUIDS`, or a bounded Challenger ladder seed. Keep explicit seed and request counts small while using a Riot development key.

## Worker Cycle

Each sweep:

1. selects due frontier rows by platform and priority;
2. resolves recent Match-V5 IDs;
3. fetches missing match and timeline payloads;
4. writes raw payloads and normalized participant, matchup, item, skill, combat, and objective facts;
5. returns discovered participants to the frontier;
6. runs bounded rank and account-alias enrichment lanes;
7. refreshes due analytics read models and summoner-profile summaries;
8. records a heartbeat, refresh status, and regional request-budget events.

Live lookups can enqueue low-sample participants with `source='live-backfill'`. That improves later champion context without blocking the live response.

## Patch Window and Prewarming

`COLLECTOR_CURRENT_PATCH` sets the ingestion boundary. Check the worker setting against `currentPatch` from `GET /api/analytics/patches`. With retention set to two, for example, `16.24` accepts `16.24` and `16.23`. Older matches stop the frontier walk.

The window stops at the start of a season. Moving from `16.24` to `17.1` archives **both** departing patches. The new window initially contains only `17.1`. Check the [last verified backup](storage-policy.md#backup-and-restore) before advancing.

Analytics refreshes do not consume Riot API budget. They read local ClickHouse data and rebuild compact item-slot, guide, win-condition, and profile summaries.

### Catalog checks

When advancing the patch window, `patchctl` compares the collector patch and target patch in Data Dragon. Look for `catalog review` in the update log. The check flags champions without strategy profiles, changes to eligible non-boot build items, and conflicts between selected build labels and Riot tags. A warning or failed catalog check leaves rollover running. The archive step still requires the archived patch's item data.

For an independent check, run `go run ./cmd/patchctl -action check-catalog` from `core`. This command reads public Data Dragon files and exits nonzero on findings or a failed lookup. It needs neither ClickHouse nor a Riot key. Set `COLLECTOR_CURRENT_PATCH` to the comparison patch, otherwise the embedded profile catalog version is used. The target defaults to the latest available version and can be set with `-patch`.

For a missing champion, review the kit and add a ten-point profile in `core/internal/winconditions/champion_profiles.json`. Update the catalog version, tests and relevant guide examples. Until then, WinRift keeps collecting games and identifies the missing champion in the live comparison. New win-condition summaries omit both teams from affected games. Recompile retained matches after adding a profile to include them. Archived summaries do not change automatically.

For an item change, review `BuildVariantItemTags` against the patch's item data. Keep older IDs when they still refer to the same item in archived games. The checks compare names and tag sets and test selected AP, armor penetration, critical strike and defensive signals. Changes confined to an item's passive may still need manual review.

### Prewarming

Champion-page readiness has priority at worker startup:

- every canonical champion is warmed for the current patch;
- champions without enough current-patch guide data receive a mature fallback;
- every canonical champion is warmed for every selectable archived patch;
- automatic-role and resolved-role aliases are stored;
- changing retained patches are refreshed on schedule;
- immutable archived bundles remain reusable for 30 days;
- common retained-patch matchup bundles are warmed within a hard cap.

Worker readiness markers and the full champion/patch performance audit prevent a production deploy from completing while canonical pages are cold, incomplete, or slow.

## Production Key Rotation and Rollover

After obtaining a new Riot development key, run on the production host:

```bash
riotkey
```

The helper hides the entered key, displays only a masked preview, and requires explicit confirmation. It preserves the running immutable image, pauses worker/monitor activity, updates the server-local env file, checks Data Dragon for a newer patch, archives data outside the new retention window in bounded batches, recreates the API, and restarts monitoring and collection.

After a patch change, the helper takes one native snapshot before restarting collection. Transfer and verification continue on the server. A backup warning leaves the collector restart sequence in place. Check the backup status separately from Riot key success.

From another machine with a WinRift clone and SSH access, use the [Riot key updater app](../ops/prod/README.md#riot-key-updater-app). Enable the latest-patch option to match the server command's patch behavior. The [terminal launcher](../ops/prod/README.md#terminal-launcher) offers the same option as `--rollover`.

Useful exceptions:

- `refresh-riot-key --no-patch-rollover` performs a deliberate key-only refresh.
- `refresh-riot-key --show-key` reveals the full key only when explicitly requested.
- `refresh-riot-key --no-restart` is intended for isolated env-file tests.

On retry, a patch with closed snapshots and no raw matches keeps its existing summaries. The helper can finish interrupted pruning. Missing or incomplete snapshots without raw matches and a mix of retained and pruned platforms require inspection. Stop the retry loop and check each platform before continuing. If interrupted, the helper restores monitoring and leaves the worker stopped.

## Failure Behavior

| Condition | Behavior |
|---|---|
| Riot `401` or `403` | Write the auth marker; stop the worker; keep cached/static/analytics API routes available. |
| Riot `404` | Treat as ordinary absence, such as an unknown Riot ID or no active game. |
| Riot `429` | Honor `Retry-After` within the configured ceiling; otherwise defer the region until a later cycle. |
| Regional budget exhausted | Wait for that region's window while other regions or local refresh work may continue. |
| Analytics refresh failure | Record the failure and keep the previous compiled snapshot readable. |
| Missing or down worker | Monitor container state and heartbeat; alert only when the worker is configured as required. |

The worker heartbeat and refresh-status files are shared with the monitor. In production, `MONITOR_WORKER_REQUIRED=true` and `MONITOR_WORKER_CONTAINER_NAME=winrift_worker` distinguish an intentionally disabled worker from an unexpected stop.

## Request Budget

For each region, usable requests per cycle are calculated as:

```text
usable = min(bucket_size, bucket_size * cycle / bucket_window) - reserve
```

With the default 100-request, 120-second bucket and a 10-request reserve, the worker can use 90 requests per region per window. A frontier row costs one match-ID request plus two requests for each new match: one match payload and one timeline payload. Rank and alias enrichment are separately capped but share the same regional budget.

The reserve protects interactive account and live-game requests. Do not increase collector throughput merely because a short test pass succeeds; sustained Riot limits and daily development-key behavior are the real constraints.

## Shutdown

Use the canonical shutdown path after collection:

```bash
make down
make status
```

`make down` includes the worker and monitor profiles and removes orphan containers. Avoid profile-less `docker compose down` as the normal path after running the collector, because it can leave a profile-gated worker behind.
