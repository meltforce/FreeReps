# Server Development

## Wire formats

**`specs/` is the source of truth for wire formats** — `hae-export-format.md`,
`hae-rest-api.md`, `alpha-progression.md`, `hevy-api.md`, `withings-api.md`,
`opengym-api.md`,
`database-schema.md`. Read the spec before changing an ingest path. *Why:* the
payloads come from third-party apps whose shape is not derivable from this repo,
and a mismatch surfaces as silently dropped rows rather than an error (see
[`archive/INCIDENTS.md`](../archive/INCIDENTS.md), 2026-04-08).

Upstream references not reproduced in `specs/`:

- [Health Auto Export — export formats](https://help.healthyapps.dev/en/health-auto-export/export-format/)
- [Health Auto Export — server connection (TCP/MCP)](https://help.healthyapps.dev/en/health-auto-export/automations/server-connection/)
- [HealthyApps reference server](https://github.com/HealthyApps/health-auto-export-server) — the Grafana-based implementation this project's ingest was checked against

## Querying the deployed database

A query against `freereps-db-1` bounds `health_metrics` by `time` and runs under
`SET statement_timeout = '20s'`. *Why:* the host has 2048 MB, and an aggregate
over every chunk of the hypertable was killed for memory and restarted the
database server on 2026-09-27 (`archive/INCIDENTS.md`).

## Integration tests

`go test ./...` skips them. They need a PostgreSQL server in `FREEREPS_TEST_DSN`
and run with `-tags integration`. CI does not run them.

The deployed database publishes no port outside its compose network, so the DSN
points at a scratch container. Docker Desktop is installed on the development
Mac — its CLI is not on the PATH a tool call inherits, so call it by path:

```bash
export PATH="/Applications/Docker.app/Contents/Resources/bin:$PATH"
docker run -d --name freereps-scratch \
  -e POSTGRES_DB=freereps_scratch -e POSTGRES_USER=freereps \
  -e POSTGRES_PASSWORD=scratch -p 55432:5432 \
  timescale/timescaledb:latest-pg16

FREEREPS_TEST_DSN='postgres://freereps:scratch@localhost:55432/freereps_scratch?sslmode=disable' \
  go test -p 1 -tags integration ./...
```

`-p 1` runs one package at a time. The packages share the scratch database, and
`TRUNCATE workout_sets` in `internal/ingest/alpha` empties the table under the
`opengym` test when both run at once.

Where Docker is unavailable, the same container runs on the homelab host behind
a tunnel (smokey since 2026-11-04, which the other in-house apps share — remove
the scratch container when done):

```bash
ssh root@smokey 'docker run -d --name freereps-idem \
  -e POSTGRES_PASSWORD=scratch -e POSTGRES_USER=freereps -e POSTGRES_DB=freereps_idem \
  -p 127.0.0.1:15432:5432 timescale/timescaledb:latest-pg16'
ssh -f -N -L 15432:127.0.0.1:15432 root@smokey
ssh root@smokey 'docker rm -f freereps-idem'   # and kill the tunnel
```

The helpers refuse to run against a database named `freereps`, because they
delete test data: the `storage` tests remove their own user's rows, and
`internal/ingest/alpha/ingest_integration_test.go` runs `TRUNCATE workout_sets`.
*Why the scratch server rather than a fake:* the property these tests
check is enforced by a unique constraint, so a fake store would assert the
fake's behaviour — see the 2026-08-10 entry in [`archive/INCIDENTS.md`](../archive/INCIDENTS.md).

**Rehearsing a data migration.** The same container takes a restore of the
deployed data, which is how the two dedupe migrations were checked before they
ran in production: `pg_dump --data-only --table=workout_sets` from
`freereps-db-1`, load it into a database that has the migrations applied up to
the one under test, then run the binary with `-migrate-only` from a directory
holding a `migrations/` copy and a config pointing at the scratch server.
