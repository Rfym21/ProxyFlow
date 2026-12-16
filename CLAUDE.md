# ProxyFlow contributor guide

ProxyFlow is an upstream proxy pool and TCP load balancer, using Go 1.24 and a React
management console. The unified listener (8280) detects HTTP versus SOCKS5 by peeking
the first byte. Preserve the same bufio.Reader throughout protocol detection and
CONNECT/SOCKS handling; reading the raw connection again loses buffered bytes.

## Storage and identity

SQLite is the persistent source of truth. internal/storage uses database/sql and
modernc.org/sqlite v1.38.2, pure Go / CGO_ENABLED=0. PROXY_DB defaults to
data/proxyflow.db. One instance owns one database. WAL, foreign_keys, 5s busy timeout
and synchronous=FULL apply to connections. Writer and bounded reader connections are
separate. The write coordinator holds its mutex through transaction commit and atomic
routing-snapshot publication. Failed writes and COMMITs must roll back the connection;
never mutate the snapshot first. Do not bypass this coordinator for runtime writes.

Full models.FormatURL / parsed url.URL.String() is the identity everywhere, including
client caching, selection, checks, deduplication and exports. Preserve escaping,
password presence, IPv6, path, query and fragment; do not deduplicate by Host or Type.
HTTP and HTTPS share a protocol family but retain distinct URL identities.

proxies holds active/failed/deleted state and revision; sources and proxy_sources keep
all source relationships. Routing requires active state plus an enabled present source.
Display owner is the first enabled source by priority. Append/replace only modifies
the target group. Imports/subscriptions never implicitly restore failed/deleted rows.
manual:default always exists; migrated absolute paths remain writable group keys.

## Settings, migration and subscriptions

PROXY_DB is the ONLY application environment input, default data/proxyflow.db.
No automatic dotenv load and no runtime reads of old service environment variables.
Settings are initialized by the local init command (or explicit migrate-legacy
--legacy-env FILE), persisted as one revisioned JSON row, and maintained by the
API_KEY-authenticated settings UI/API. New installs generate a private 0600 bootstrap
key file; never open an unauthenticated initialization endpoint. GET settings must not
return the API key or proxy password. Rotation and subscriptions are live; listeners,
authentication, connection limits, logging and check parameters require restart.
configure --settings FILE is an explicit offline recovery command, not an env fallback.

Old files are only explicit one-time command inputs. Completion and settings markers
are independent; preserve original files and fail atomically. Completed migrations do
not re-read even missing inputs. Old failure aliases MUST use original p.URL.Host.
Persist raw failure evidence and exact explicit bindings; a lossy alias on a new remote
identity requires mapping, never guessing first arrival across sources. Schema-1
failure evidence loss requires explicit hash-verified audit, preserving the marker.
Schema-3 upgrades must check unresolved aliases against active full URLs before
publishing routes; pause an unsafe snapshot and retain exact-URL mapping access.

Subscriptions and intervals come from SQLite settings. Restore stored snapshots first;
never disable them from missing old environment values. Each fetch replaces its source
transactionally; persist a source generation advanced by enable/disable, capture it
before fetch and validate it in the committing transaction. Reject late responses from
old generations, and schedule a fresh fetch on re-enable even at interval zero. Reject
empty/invalid/oversized/failing responses. Unchanged routing lifecycle must keep check tokens valid. Truly stale or
unstarted batch entries count skipped, not invalid. Closing cancels and waits workers.

## API and console constraints

API_KEY protects management endpoints (query key first, then X-API-Key). Lists combine
filters in SQL before LIMIT/OFFSET, count and page within one read transaction. Preserve
20 default/100 cap, page clamping, empty array semantics and whole-pool country counts.
Thousands of proxies are normal: never return all rows and paginate only in the browser.
Preserve cross-page selection, clear-on-filter-change, selected-only validation, the
white/orange glass UI and compact phone rows.

Management checks retain invalid proxies; get-proxy?check=true saves results and failed
eviction atomically. Sequence/revision/geo generation reject stale results. Results and
batch progress commit together; restart changes running jobs to interrupted. Stop API
admission and cancel/wait for all checks and subscriptions before closing the database.

## Forwarding behavior to preserve

Ordinary HTTP requests use internal/client and per-full-URL http.Client caches.
CONNECT/SOCKS5 use direct connection paths. maxRetryCount only limits normal HTTP;
CONNECT/SOCKS retry against pool size. HTTPS upstreams intentionally accept self-signed
proxy certificates (InsecureSkipVerify only for HTTPS upstream); do not tighten this as
an unrelated change. authUsername/authPassword are shared across entry protocols.
accessLog controls access lines, not operational/error logs.

## Builds and verification

- go test ./..., go test -race ./..., go vet ./...
- web/: npm ci, npm run build, then start an isolated instance and check the console
- bash scripts/build-with-web.sh [output]: frontend plus CGO_ENABLED=0 embedweb binary
- Dockerfile builds both frontend and Go; mount the whole /app/data (DB/WAL/SHM)
- Release builds embed the frontend for existing Windows/macOS/Linux architectures

Tests must use temporary DBs, synthetic proxies and local upstreams, never production
files. Do not deploy or start production Compose without authorization. Update
settings.example.json, .env.example (PROXY_DB only) and both READMEs for configuration or storage behavior changes.
