# ProxyFlow

[中文](../README.md)

ProxyFlow is a Go 1.24+ upstream proxy pool with one HTTP/SOCKS5 entry point and an API_KEY-protected React console. SQLite is the persistent source of truth for proxies, all source memberships, failed/deleted states, health/region results, jobs and service settings. The pure Go modernc.org/sqlite driver supports CGO_ENABLED=0.

The console retains its white/orange glass style, compact phone rows, real SQL filtering/pagination for thousands of proxies, cross-page selection, selected/all/single checks, regions and full-URL imports/exports.

## New installation

**PROXY_DB is the only application environment setting**, defaulting to data/proxyflow.db. --db is an alternative. The application does not load .env automatically. Ports, API_KEY, entry authentication, connection limits, timeout/retries, access logging, subscriptions and check parameters live directly in SQLite. Residual legacy environment variables do not influence defaults, initialization or restarts.

~~~bash
./proxyflow init
./proxyflow
~~~

init requires local filesystem access; there is no public initialization route. Default proxy/API ports are 8280/8281. Management starts with a required, nonempty persistent API key. Unless an explicit initialization JSON supplies apiKey, init generates a random key in data/proxyflow.db.bootstrap-key-* with mode 0600. It prints only the file path. Read that private file locally and log in at http://127.0.0.1:8281. Rotate the key from Settings, then remove the bootstrap file. Existing initialized settings cannot be overwritten by init.

For custom initial values, copy [settings.example.json](../settings.example.json), edit the needed fields and run:

~~~bash
./proxyflow init --settings /private/initial.json
~~~

The JSON is a one-time input. Later edits do not affect SQLite; protect any file containing credentials. Supported false/zero/empty values persist without being replaced by defaults on restart.

## Settings and activation

The authenticated Settings page and GET/PUT /api/settings manage configuration. PUT requires the revision returned by GET; conflicting saves return 409. Validation, settings and source enablement commit atomically. Failed writes do not change runtime behavior. GET omits API keys and entry passwords, returning apiKeySet/authPasswordSet flags.

| Fields | Activation |
| --- | --- |
| proxyPort, apiEnabled, apiPort | Restart; update Docker port mappings accordingly |
| newAPIKey (separate rotation field) | Immediate after commit; current browser replaces its token and cancels old polling |
| authUsername, newAuthPassword | Restart; omitted new password keeps it, explicit empty clears it |
| maxIdleConns, maxIdleConnsPerHost, maxRetryCount, requestTimeoutSeconds | Restart |
| accessLog | Restart |
| proxyURLs, proxyURLIntervalSeconds | Live; 0 means one fetch on startup/change, empty list disables all |
| checkURL, checkRetry | Restart |

Entry authentication usernames can select an exit country. When `authUsername` is `admin`, clients can authenticate to either the HTTP proxy or SOCKS5 entry with `admin-us` or `admin-US` and the configured password. Those connections use only active proxies whose persisted geo result is US. Plain `admin` keeps whole-pool rotation. The suffix must contain two ASCII letters and is matched against persisted country codes. Proxies without a measured country and requests with no matching country are rejected instead of falling back to another country. Run proxy checks first to populate exit regions.

Ports are 1–65535 and must differ while API is enabled. Connection limits are 0–1000000, retries 1–100, timeout 1–3600 seconds, subscription interval 0–86400 seconds; check/subscription URLs must use HTTP(S). API keys must contain 1–4096 bytes of printable ASCII without leading or trailing whitespace. Control characters, DEL and non-ASCII values are rejected before saving so browser requests and HTTP headers can transport the exact key. The page distinguishes persisted changes from restart-required changes; the marker clears once the new process uses them.

Example partial update (omitted fields are retained):

~~~json
{"revision":1,"settings":{"accessLog":false,"maxIdleConns":0,"proxyURLs":[]},"newAuthPassword":""}
~~~

If management is disabled, its key is lost or its port is unreachable, stop the service and use the local recovery command:

~~~bash
./proxyflow configure --settings /private/recovery.json
~~~

The recovery JSON may contain only apiEnabled/apiPort/apiKey or other needed fields. This requires local database permissions and offers no network recovery endpoint. Restart afterward. Healthcheck reads saved settings too: after saving new ports, restart promptly so checks do not address a not-yet-applied port.

## Upgrade from file storage to 2.0.0

1. Stop the previous instance and back up configuration, every proxy file and the failure file. Verify copies first. Do not use the new-install template to clear upgrade inputs.
2. Run this explicit command from the previous working directory or a copy:

~~~bash
./proxyflow migrate-legacy --legacy-env /private/old.env --db /persistent/proxyflow.db
~~~

The old dotenv file is read only as explicit one-time migration data, never from the process environment. Relative input paths use the current directory; use absolute paths as needed. Original files are not moved, removed or rewritten. Alternatively supply initialization JSON and all original inputs:

~~~bash
./proxyflow init --settings /private/initial.json --files /backup/a.txt,/backup/b.txt --failures /backup/failure-proxy.txt --db /persistent/proxyflow.db
~~~

3. legacy-files-v1 commits proxies, all memberships, failures, original failure strings/line numbers and its completion marker together. I/O errors, oversized lines and invalid/ambiguous failure records abort the entire batch. Correct and retry; ordinary invalid proxy rows are counted and skipped. /api/status migration evidence includes paths, SHA-256 and statistics without proxy credentials.
4. Settings initialization and legacy migration have separate markers: migration failure does not lock initialization. Once completed, migration never rereads modified/missing inputs or reseeds an emptied pool. On an initialized database, migrate-legacy processes only an unfinished batch and never replaces settings. In an explicitly supplied legacy dotenv file, PROXY_MIGRATE_LEGACY=false/0/no (case-insensitive) defers migration; explicit --files/--failures can run it afterward.
5. Verify identity, failures, totals and restart recovery. All subsequent operations use SQLite. Remove old environment injections; conflicting residual values are ignored anyway.

An old dotenv file without input paths defaults to proxy.txt when no subscriptions exist, and failure-proxy.txt for failures. These explicit upgrade inputs must exist. Set a nonexistent failure input explicitly empty in a migration copy, while retaining every actual failure file.

## Legacy failure aliases and subscriptions

Identity is the complete url.URL.String(): credential escaping, absent versus empty passwords, IPv6, explicit/implicit port, path/query/fragment remain distinct. Dial addresses may add default ports without changing identity. The old failure writer lost URL parts and wrote scheme + decoded credentials + original URL.Host. Local migration associates that exact alias only when unique across the entire batch; ambiguity aborts.

Subscriptions restore stored SQLite snapshots before asynchronous fetching and replace one source transactionally. Network/non-2xx/empty/invalid/truncated/over-10MiB responses retain previous snapshots. Each source has a persisted enable/disable generation captured before fetching and checked at commit. Re-enabling the same URL starts a fresh generation fetch even when the interval is zero, so an older response cannot replace the restored snapshot. Imports/subscriptions never revive failed/deleted proxies. Unchanged contents, order changes and continued ownership by another source do not invalidate health tokens.

Unresolved original failure strings, paths and line numbers persist. A new identity matching a lossy old alias rolls back the whole source and records a mapping requirement. One currently arrived remote candidate does not establish uniqueness across other or future sources. Use authenticated management:

- GET /api/legacy-failures reads original evidence and decisions (credentials included, authenticated only).
- POST /api/legacy-failures/resolve takes id and bindings, each with a full url and disposition failed/allowed. failed suppresses the URL; allowed exempts only this alias constraint and does not restore an existing tombstone.

~~~json
{"id":1,"bindings":[{"url":"http://user@host.example:80/path","disposition":"failed"}]}
~~~

Another full identity arriving from a different source still needs its own explicit decision. Host/partial credentials/arrival order are never guessed. Imports use the same guard. Retry on the next refresh or change the interval after resolving.

Early schema-1 builds did not retain original failure lines. Upgrading such a database with failures preserves data and the completion marker, sets `legacyAuditRequired`, and pauses routing instead of rereading files automatically. POST `/api/legacy-failures/audit` explicitly supplies the file and original content matching the committed SHA-256; optional decisions (line, bindings) resolve ambiguity. The audit is transactional and retryable; undecided existing remote candidates also block its commit.

An early schema-3 implementation could also have persisted an unresolved legacy failure alias beside a still-active complete proxy URL. On upgrade to schema 4, ProxyFlow checks the retained failure evidence before publishing its first routing snapshot. If an alias conflicts with an active full URL, routing pauses while all records and the one-time migration marker remain intact. Use the authenticated `/api/legacy-failures` endpoint to inspect evidence and POST an exact full-URL `failed` or `allowed` decision to `/api/legacy-failures/resolve` for every unresolved active identity. Routing resumes only after those conflicts are resolved. This repair neither rereads nor overwrites legacy proxy/failure files and does not require deleting the marker. Schema-1 hash-audit recovery remains as described above. The current database schema is version 4; startup upgrades earlier versions transactionally.

## Management API

All /api routes validate persistent API_KEY. Query key takes precedence over X-API-Key. The console uses headers; export downloads retain query-key compatibility. JSON responses contain success/message/data.

| Endpoint | Behavior |
| --- | --- |
| GET /api/status | Pool, database path, migration evidence, groups, job and audit requirement |
| GET /api/proxies, /api/geo | Combined SQL filters and pagination |
| POST /api/import | content, target, replace; atomic database-group import |
| GET /api/export | source, state, format; complete URLs |
| POST /api/proxies/delete, /restore | Full URL selection; atomic removal/explicit restore |
| POST /api/test-proxy | Retains unhealthy proxies |
| POST /api/check-all/start, /api/check-selected/start | Full/selected batch |
| GET /api/check-all/status | Persistent progress; terminal-write failure is 503, later queries retry |
| POST /api/geo/refresh | Clear regions and reject late refills |
| GET /api/get-proxy | Round robin; check=true persistently evicts failures |
| GET/PUT /api/settings | Configuration management with secrets redacted |

page/pageSize/q/type/status/country/source/state combine before SQL count and LIMIT/OFFSET. Defaults are 20 rows with a cap of 100, clamped out-of-range pages and [] for empty results. total, poolTotal, count, page, pageSize, totalPages, global country counts/unknown are included. Search is a Unicode case-normalized literal substring. Source filtering and exports use the same display owner: first enabled owner for active, first historical owner for failed/deleted; all memberships remain stored.

Default import target is manual:default. Replacement changes only that group's memberships; other owners survive. All-invalid replacements fail; duplicates can still add membership and suppressed inputs are counted. Management checks retain unhealthy proxies; get-proxy?check=true saves result and eviction together. Truly stale/untested batch entries count as skipped, never invalid. Result/progress updates are atomic; restart marks unfinished jobs interrupted.

## Docker and Compose

Initialize before starting, without legacy configuration environment variables:

~~~bash
mkdir -p data
docker run --rm -v "$(pwd)/data:/app/data" ghcr.io/rfym21/proxy-flow:latest ./main init
# Read data/proxyflow.db.bootstrap-key-* locally; log in and import at the management URL.
docker run -d --name proxy-flow -p 8280:8280 -p 127.0.0.1:8281:8281 -v "$(pwd)/data:/app/data" ghcr.io/rfym21/proxy-flow:latest
~~~

Normal Compose uses ./data too; after initialization run docker compose up -d. An empty new pool has an initialization path through the authenticated Import/Export page at http://127.0.0.1:8281. For upgrades, first run migrate-legacy in a one-shot container with the old dotenv/proxy/failure files mounted read-only and correct container-side paths.

The WARP Compose shares warp's network namespace. Initialize ./data with the independent container above, then start WARP Compose. Management port **8281 is published on warp, on loopback**, allowing first import and restore. proxy-flow has no separate port mapping. Update warp's ports after database port changes and restart.

WARP runs ./main healthcheck --check-proxy. The command opens SQLite read-only to obtain the API address and key, then requests check=true. An empty pool is unhealthy until first import. This check persistently evicts failed proxies. Ordinary healthcheck checks API status, or the configured proxy TCP port if API is disabled.

## Persistence, backup and rollback

Persist the whole /app/data directory, including DB/WAL/SHM. A writable directory and one owning process per database are required. FULL synchronization, foreign keys, serialized writes and commit-before-snapshot publication maintain consistency. Multiple live processes sharing a database do not synchronize routing snapshots.

Stop writers and close normally before copying the directory, or use SQLite online backup APIs; never copy only a live .db and ignore WAL. Databases/backups contain proxy credentials and management keys. Original files are historical backups. Before rolling back to the file version, stop writes and export active and state=failed lists through authentication into new files. Preserve the database and completion marker.

## Build and verification

~~~bash
go test ./...
go test -race ./...
go vet ./...
bash scripts/build-with-web.sh ./proxyflow
GOTOOLCHAIN=go1.24.0 bash scripts/verify-sqlite-builds.sh
python3 scripts/verify-storage-smoke.py /absolute/path/proxyflow
python3 scripts/verify-settings-smoke.py /absolute/path/proxyflow
python3 scripts/verify-legacy-guards.py /absolute/path/proxyflow
python3 scripts/verify-sqlite-docker.py local-image:tag
~~~

The storage smoke script accepts --serve for an isolated preview. With external playwright-core exposed by NODE_PATH, run verify-management-browser.cjs, verify-settings-browser.cjs and verify-management-races.cjs. All verification uses temporary data and local synthetic upstreams.

Late legacy migration checks existing active identities before committing failure evidence and its completion marker. An unresolved lossy alias rolls the whole batch back; preserve originals and reconcile full URLs in a migration copy before retrying. Re-enabling historical sources and explicitly restoring proxies use the same guard. An unresolved match returns 409 and leaves settings, revision, keys and routing unchanged.

Builds need Go 1.24+ and Node 22+. Releases include Windows/386, Windows/amd64, macOS/Linux amd64/arm64. Windows drive DSNs use file:///C:/... and follow platform filename rules (? is invalid on Windows). The Windows binaries were tested under Wine.
