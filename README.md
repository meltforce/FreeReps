# FreeReps

**F**reely hosted **Re**cords, **E**valuation & **P**rocessing **S**erver

A self-hosted server that collects health and training data from Apple Health,
Oura, Withings, Garmin, Hevy, openGym and Alpha Progression, stores it persistently, visualizes
it through a web dashboard with freely configurable correlations, and exposes it
as an MCP server for LLMs.

> **FreeReps for iOS 2.4 is available in the
> [App Store](https://apps.apple.com/us/app/freereps/id6760661354).** It syncs
> nutrition from food loggers such as Yazio and running dynamics, and the
> server address takes a port. Daily nutrition totals need a FreeReps server
> 2.4; the app works with server 2.3.1 and later. See [iOS app](#ios-app).

## Dashboard Features

- **Daily overview** — the four hero numbers are chosen per user, each with its
  own sparkline, above a table of every visible metric
- **Correlation explorer** — any metric against any other, as a scatter plot
  with an overlay, Pearson r, and r recomputed at four lags from one payload
- **Sleep** — hypnogram, stage composition, and HR, HRV and SpO2 through the
  night
- **Nutrition** — calories, protein, carbohydrates and fat per local calendar
  day, with days that have no entry shown as not recorded; listed once there is
  intake data
- **Workouts** — heart rate zones against a maximum the user sets or FreeReps
  estimates from a date of birth, the GPS route on a map, and the sets of a
  strength session
- **Metrics** — time series with a moving average and a normal range band
- **Trends** — small multiples across the metric set, over a selectable window
- **Settings** — per-metric visibility, which metrics the ingest accepts,
  source priority per category, the integrations, the ingest log, and the alert
  channel

## Screenshots

Each pair below is served in the colour scheme your client asks for. The MCP
capture is a screenshot of Claude Desktop, so it has one version only.

| Dashboard | Sleep |
|:-:|:-:|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard-dark.png"><img alt="Dashboard" src="docs/screenshots/dashboard.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/sleep-dark.png"><img alt="Sleep" src="docs/screenshots/sleep.png"></picture> |

| Workouts | Metrics |
|:-:|:-:|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/workouts-dark.png"><img alt="Workouts" src="docs/screenshots/workouts.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/metrics-dark.png"><img alt="Metrics" src="docs/screenshots/metrics.png"></picture> |

| Correlations | Trends |
|:-:|:-:|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/correlations-dark.png"><img alt="Correlations" src="docs/screenshots/correlations.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/trends-dark.png"><img alt="Trends" src="docs/screenshots/trends.png"></picture> |

| MCP |
|:-:|
| ![Claude MCP](docs/screenshots/claude-mcp.png) |

| iOS app | | | |
|:-:|:-:|:-:|:-:|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ios/framed-dashboard-dark.png"><img alt="Sync dashboard" src="docs/screenshots/ios/framed-dashboard.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ios/framed-syncing-dark.png"><img alt="Sync in progress" src="docs/screenshots/ios/framed-syncing.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ios/framed-widget-dark.png"><img alt="Home Screen widget" src="docs/screenshots/ios/framed-widget.png"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ios/framed-settings-dark.png"><img alt="Settings" src="docs/screenshots/ios/framed-settings.png"></picture> |

## iOS app

[FreeReps for iOS](https://apps.apple.com/us/app/freereps/id6760661354) sends
Apple Health data straight to your server:

- **Only what changed** — after the first backfill, each sync sends what
  HealthKit added since the previous one.
- **A sync where you want it** — the Sync tab, a Home Screen widget that shows
  the last sync, or the Shortcuts action "Sync Health Data" for Siri, the Action
  button and personal automations. There is no background sync: HealthKit is
  unreadable while the iPhone is locked.
- **A fixed set of data** — 61 HealthKit types covering activity, body, vitals,
  nutrition, sleep, workouts with routes, blood pressure and state of mind. Diagnoses,
  clinical records, prescriptions and symptoms are not read.
- **Your server decides** — metrics switched off in **Settings → Ingest** are
  skipped before the app reads HealthKit.

Version 2.4 needs iOS 27 and a FreeReps server 2.3.1 or later; daily nutrition
totals need a server 2.4. Setup, the Shortcuts
triggers that work and the developer notes are in [`app/README.md`](app/README.md).

## Why FreeReps?

Apple Health collects extensive data but offers no way to relate metrics to each other, no API for external analysis, and no export into a queryable system you own.

Other apps compute scores but are closed-source, subscription-based, and opaque. FreeReps takes the opposite approach: **raw data + flexible visualization + LLM for interpretation**.

## Architecture

```
  Apple Health ──┐
  (iPhone/Watch) │
                 ├─ FreeReps iOS app ─────── HTTPS POST ───┐
                 └─ Health Auto Export ───── HTTPS POST ───┤
                    (compatibility)                        │
  Alpha Progression CSV ──────── upload / POST /ingest/alpha┤
                                                           ▼
   Oura API v2    ←── OAuth2, 30 min ───┐    ┌──────────────────────────────┐
   Withings API   ←── OAuth2, 30 min ───┼───→│        FreeReps Server       │
   Hevy event feed←── API key, 30 min ──┤    │                              │
   Garmin runs   ←── API key, hourly ───┤    │                              │
   openGym state  ←── paired, 30 min ───┘    │  Ingest ─→ Storage           │
                                             │            PostgreSQL +      │
                                             │            TimescaleDB       │
                                             │              │               │
                                             │   source-priority dedup at   │
                                             │   query time, per category   │
                                             │              │               │
                                             │  ┌───────────┼───────────┐   │
                                             │  ▼           ▼           ▼   │
                                             │ Web         MCP        Alert │
                                             │dashboard  stdio +     watcher│
                                             │          HTTP /mcp           │
                                             └──┼───────────┼───────────┼───┘
                                                ▼           ▼           ▼
                                             browser     Claude   ntfy topic
```

Every inbound channel writes into one store, and overlapping measurements are
resolved when a query runs rather than at ingest — see
[`archive/DECISIONS.md`](archive/DECISIONS.md), 2026-03-25.

## Design Principles

- **Privacy first** — Measurements stay on your server. FreeReps sends nothing
  outbound except the calls to the sources you connect and, if you enable it,
  the alert POST to a topic you name. No telemetry.
- **Self-hosted** — Runs on your own server/homelab.
- **Data over scores** — Raw data + visualization + LLM instead of proprietary algorithms.
- **Flexible over opinionated** — Correlation explorer instead of hard-wired dashboards.
- **Single binary** — Go binary with embedded web UI.

## Tech Stack

| Component | Technology |
|-----------|------------|
| Backend | Go (single binary with embedded frontend), chi router, pgx |
| Frontend | React 19 + Vite + TypeScript + Tailwind CSS 4 |
| Charts | uPlot (time series, sparklines, hypnogram), Leaflet (workout routes) |
| Database | PostgreSQL + TimescaleDB (hypertable on `health_metrics`) |
| Auth & Networking | [Tailscale](https://tailscale.com/) (tsnet) — zero-config TLS + identity |
| MCP | [mcp-go](https://github.com/mark3labs/mcp-go), stdio + Streamable HTTP |
| Migrations | [golang-migrate](https://github.com/golang-migrate/migrate), applied at startup |
| Config | YAML, with `FREEREPS_*` environment overrides |
| Deployment | Docker Compose |

The Go toolchain version is pinned in [`server/go.mod`](server/go.mod), the
frontend dependency versions in
[`server/web/package.json`](server/web/package.json).

## Prerequisites

- **A way to reach and authenticate to the server**, one of the two in [Access](#access): [Tailscale](https://tailscale.com/) (the default; no passwords or API keys, access is controlled by your tailnet), or application login behind a reverse proxy that terminates TLS.
- **An iPhone with Apple Health data**, sending it through the [FreeReps iOS app](#freereps-ios-app) (iOS 27 or later). [Health Auto Export](#health-auto-export-ios) is accepted for compatibility.
- **[mcp-proxy](https://github.com/sparfenyuk/mcp-proxy)** (optional) — Needed only by an MCP client that speaks stdio alone; it bridges stdio to the HTTP endpoint. Install with `brew install mcp-proxy` or `pip install mcp-proxy`.

## Quick Start

```bash
git clone https://github.com/meltforce/FreeReps.git
cd FreeReps/server
cp config.example.yaml config.yaml
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > .env
# Edit config.yaml: choose Tailscale or application login
docker compose up -d
```

The database password comes from `.env` and replaces the one in `config.yaml`.
PostgreSQL takes it only when it creates the database. **An installation from
before this variable existed** has the password `freereps`; change it in the
running database, then start with the new one:

```bash
cd FreeReps/server
echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" >> .env
. ./.env
docker compose exec db psql -U freereps -c "ALTER USER freereps PASSWORD '$POSTGRES_PASSWORD'"
docker compose up -d --build
```

`docker-compose.yml` publishes port 8080 and the database on `127.0.0.1` only.
For a reverse proxy on another host, set `FREEREPS_HTTP_BIND` in `.env` to the
address it connects to, and switch on [application login](#access) first:
without it and without Tailscale, anyone who reaches the port reads and writes
the health data.

To use the pre-built image from Docker Hub instead of building locally, replace the `app` service's `build: .` with `image: meltforce/freereps:latest` in `docker-compose.yml`.

## Access

Two modes; `config.yaml` selects one.

**Tailscale (default).** With `tailscale.enabled: true` FreeReps joins the
tailnet as its own node ([tsnet](https://tailscale.com/kb/1244/tsnet)), serves
HTTPS under `https://<hostname>.<tailnet>.ts.net` and identifies each request by
the Tailscale login behind it. There is nothing to sign in to and no API key.

**Application login.** An `auth:` block switches on sign-in through an OIDC
provider, local passwords or both, and personal access tokens for everything
that is not a browser. With `tailscale.enabled: false` the server listens on
plain HTTP at `server.port` and belongs behind a reverse proxy that terminates
TLS; `auth.base_url` is the address users reach. The keys are in
[`server/config.example.yaml`](server/config.example.yaml).

Without Tailscale the server can ensure neither that it is private nor that the
connection is encrypted. Both are the operator's responsibility: terminate TLS
in front of it, do not publish the plain-HTTP port, and decide who can reach the
address.

- **Accounts.** `accounts.policy: closed` (default) admits only existing
  users; `oidc_auto` creates a user at the first OIDC login, optionally limited
  by `allowed_email_domains`. `oidc.link_by_email: true` signs an existing user
  in whose login equals the provider's email claim — which carries the users of
  a Tailscale installation over when the provider is a Tailscale IdP. The
  first user with a Tailscale login is admin; `auth.initial_admin` names the
  admin of a fresh installation.
- **Tokens.** **Settings → Account** creates tokens (`freereps_pat_…`), sent as
  `Authorization: Bearer <token>`. Scope `api` is for the iOS app and Health
  Auto Export; scope `mcp` is for `/mcp`, which a browser
  session does not satisfy.
- **iOS app.** From app 2.3.0, **Sign In** in the app's settings opens the server's login in
  a browser sheet and receives a token of its own (scope `api`, named after
  the device, no expiry); **Sign Out** revokes it. The handoff is an
  authorization code flow with PKCE: `/app-login/authorize`, then
  `POST /api/v1/app-login/token`.
- **Command line**, for an instance without OIDC or without a browser at hand:

  ```bash
  freereps auth create-user [--admin] <username>      # password from stdin; needs methods: [password]
  freereps auth create-token --user <login> --name <name> --scope api|mcp [--expires 90d]
  ```

With both `auth:` and Tailscale enabled, a request without session or token
falls back to the Tailscale identity. Without either, every request is user 1:
local development only.

## Data Sources

Apple Health data reaches FreeReps through the FreeReps iOS app. Deliveries from
Health Auto Export are still accepted. Both post to `/api/v1/ingest` and both write their rows
with an empty source; the server tells them apart by the client
(`health_metrics.client`), and where both delivered the same window the app's
rows count — see [`archive/DECISIONS.md`](archive/DECISIONS.md), 2026-09-25.

### FreeReps iOS app

1. Install [FreeReps](https://apps.apple.com/us/app/freereps/id6760661354) on
   an iPhone that reaches the server, through the tailnet or a public address.
2. In **Settings**, set the server's host, tap **Sign In** if the server uses
   application login, and grant the Apple Health permissions. On iOS 27, choose **All Recorded Data** in the
   second permission step; **Past 30 Days** hides everything older.
3. Under **Advanced**, choose how far back the first sync reaches, then tap
   **Full Sync** on the Sync tab.

Later syncs send only what HealthKit added. The app identifies itself with
`X-FreeReps-Client: freereps-ios`; its ingests appear as `freereps_ios` in
**Settings → Ingest**. [`app/README.md`](app/README.md) has the details.

### Health Auto Export (iOS)

Kept for compatibility: the endpoint and the payloads it accepts today stay, and
no new Health Auto Export features are added. Use the FreeReps iOS app where the
iPhone runs iOS 27.

[Health Auto Export](https://www.healthyapps.dev/apps/health-auto-export/) reads
HealthKit on the iPhone and posts JSON to a URL on a schedule.

**Setting up the REST automation:**

1. Open **Settings → Ingest** in FreeReps and copy the server URL shown there
   (`https://<your-host>/api/v1/ingest`).
2. In Health Auto Export, create an automation of type **REST API**, paste that
   URL, and set the format to **JSON**.
3. Select the metrics and workouts to export. Aggregation and period are the
   app's own settings; `sinceLastSync` keeps each delivery to what is new.
4. Save it. **Settings → Ingest** lists the last 25 deliveries with the row
   counts each one carried.

On a Tailscale installation the automation needs no API key — Tailscale
authenticates the request. With [application login](#access), add the header
`Authorization: Bearer <token>` (scope `api`) to the automation. The payload shape FreeReps
accepts is written down in
[`server/specs/hae-rest-api.md`](server/specs/hae-rest-api.md).

A REST automation delivers from the moment it is set up. Older data comes from
the FreeReps iOS app, which reads the types it supports as far back as its
settings allow.

### Oura Ring

FreeReps integrates directly with the Oura API v2 to pull ring data. Syncs every 30 minutes with 90-day initial backfill.

**Data synced:**
- **Oura-exclusive** — readiness score, sleep score, activity score, temperature deviation, stress, recovery, resilience, cardiovascular age
- **Overlapping with Apple Watch** — heart rate, HRV, SpO2, respiratory rate, steps, active calories, workouts, sleep sessions/stages

**Source priority dedup:** When both Oura and Apple Watch report the same metric, FreeReps deduplicates at query time using configurable source priority (Settings > Source Priority). Only the highest-priority source's data is shown — no double-counting.

#### Oura Setup

1. **Register an Oura API app** at [cloud.ouraring.com/oauth/applications](https://cloud.ouraring.com/oauth/applications):
   - Redirect URI: the exact value shown under Settings > Oura Ring. FreeReps
     derives it from the address you reach it on, so it needs no configuration —
     see [Redirect URIs](#redirect-uris) if you need to pin it.
   - Privacy Policy URL: your FreeReps website's privacy page
   - Terms of Service URL: your FreeReps website's terms page
   - Enable all scopes

2. **Enter credentials in FreeReps**: Go to Settings > Oura Ring, enter your Client ID and Client Secret, click "Save Credentials"

3. **Authorize**: Click "Authorize with Oura", approve access on Oura's page. You'll be redirected back to FreeReps.

4. **Sync starts automatically** every 30 minutes. Use "Sync Now" for immediate sync. Check Settings > Import Logs for sync status.

### Withings

FreeReps reads weight, body composition and blood pressure directly from the
Withings Public API. Syncs every 30 minutes with 90-day initial backfill.

**Data synced:** weight, fat ratio, fat mass, fat free mass, muscle mass, bone
mass, body water, blood pressure (systolic/diastolic) and the pulse the cuff
records with each reading.

The same measurements also reach FreeReps through Apple Health, where they
arrive only once the Health app has synced. The default source priority puts
Withings first, so the direct read wins wherever both cover a day. The Apple
Health path is not disabled — it remains the only route for an installation
without a Withings account.

#### Withings Setup

1. **Register an app** in the [Withings Partner Hub](https://developer.withings.com/dashboard/).
   The Public API tier requires no contract and no approval.
   - Redirect URI: the exact value shown under Settings > Withings. It follows
     the address you reach FreeReps on, so renaming a host changes it — and the
     OAuth callback is the only place that breaks, because token refresh sends no
     redirect URI. See [Redirect URIs](#redirect-uris).
   - Scope: `user.metrics`

2. **Enter credentials in FreeReps**: Settings > Withings, enter Client ID and
   Client Secret, click "Save credentials".

3. **Authorize**: Click "Authorize with Withings" and approve access. The
   authorization code is valid for 30 seconds, so complete the redirect rather
   than leaving the consent page open.

4. **Sync starts automatically** every 30 minutes. Use "Sync now" for an
   immediate run; Settings > Import Logs carries the outcome.

### Redirect URIs

Both OAuth integrations need a redirect URI registered with the provider, and it
has to match what FreeReps sends — the provider compares the value from the start
of the flow with the one sent when the code is exchanged.

**FreeReps derives it per request** from the origin you reached it on:
`https://<host>/oura/callback` and `https://<host>/withings/callback`. A reverse
proxy's `X-Forwarded-Proto` and `X-Forwarded-Host` are honoured. The current value
is shown in the Settings tab of each integration, which is the value to paste into
the provider's form.

**Pin it** where the derived value is not stable or not the registered one — the
UI answering on several names, or a proxy under a name the headers do not carry:

```yaml
server:
  base_url: "https://freereps.example.ts.net"   # scheme and host only
```

`FREEREPS_SERVER_BASE_URL` overrides the same value. A path in it is refused at
startup rather than producing a URI the provider rejects at the end of a flow.

### Garmin

FreeReps reads runs from Garmin Connect over the
[Personal API](https://connect.garmin.com/app/settings/personalApiToken), which
is read-only and meant for your own account. The first sync walks the whole
history and can take hours, because requests are paced and Garmin limits them;
it resumes where it stopped. After that a sync every hour lists the last seven
days. Wire format and rules:
[`server/specs/garmin-api.md`](server/specs/garmin-api.md).

**Data synced:** runs only, from the original FIT file of each: distance, time,
energy, heart rate, elevation and route. The file itself is stored in the
database, so later versions can read laps and intervals from it. Health metrics
and other sports are not imported.

**Duplicates:** a run that overlaps a stored one from another source by at least
80 % gets no second row. The stored workout gains the route it lacks, and
Garmin's heart rate if its own is sparse. The same rule applies when the copy
from Apple Health or Oura arrives later. Edits and deletions made in Garmin
Connect are not carried over.

#### Garmin Setup

1. **Create a key** on the Personal API page in Garmin Connect and note the
   expiry date you chose.
2. **Enter both in FreeReps**: Settings → Garmin. The key is verified against
   Garmin before it is stored.
3. **Replace the key before it expires.** Keys cannot be renewed; the alert
   watcher sends a message 14 days ahead.

The server needs outbound access to `personal.connectapi.garmin.com`. The
interval is `garmin.sync_interval` in `config.yaml`, default `1h`.

### Hevy

[Hevy](https://www.hevyapp.com/) is the strength training source. FreeReps polls
`GET /v1/workouts/events?since=` every 30 minutes, which carries creations,
updates *and* deletions, so a correction made in the app reaches the server on
the next run. Hevy's webhook is not used —
[`archive/DECISIONS.md`](archive/DECISIONS.md), 2026-08-04, has the reasoning.

**Data synced:** sessions with exercise, set, rep, weight and effort data. RPE
and RIR are stored on their own scales rather than converted at ingest. The
exercise catalog is pulled as well, which is what supplies the muscle group per
exercise.

**Derived from it:** volume per muscle group, tonnage (`SUM(weight_kg * reps)`,
external load only) and estimated 1RM per exercise per session (Epley over reps
plus reps in reserve). Tonnage is materialised into `health_metrics` as
`strength_tonnage`, so it can be correlated against sleep, HRV or readiness like
any other series.

#### Hevy Setup

1. **Get an API key** from Hevy (Hevy Pro, developer settings).
2. **Enter it in FreeReps**: Settings → Hevy, paste the key, set **Sync from**
   to the first date to import, click save. The key is verified against Hevy
   before it is stored.
3. **Sync runs every 30 minutes.** Use "Sync now" for an immediate run;
   Settings → Import Logs carries the outcome.

The **Sync from** cutoff is what keeps a Hevy history and an imported Alpha
Progression history from covering the same period twice — the training
aggregates sum across sources without filtering on one.

### openGym

[openGym](https://github.com/DuarteSantos8/openGym) is a self-hosted workout
logger and the planned successor to Hevy. FreeReps checks the profile's revision
(`GET /api/data/rev`) every 30 minutes and reads the state (`GET /api/data`) when
it changed. A workout is rewritten only when its mapped sets changed, and a
workout deleted in openGym is removed. Wire format and design:
[`server/specs/opengym-api.md`](server/specs/opengym-api.md).

openGym serves catalogue ids, not exercise names. `exercise_name_map` maps each
id onto the Hevy catalog, so a lift keeps its name and muscle groups across the
switch. An unmapped id is stored as `openGym exercise <id>` and counted as
unmapped until a map row is added. Assisted exercises and set shapes not yet
observed (timed, cardio, per-side, rest-pause) are refused and fail the run
until they are decided.

#### openGym Setup

1. **Mint a pairing code** in openGym: Settings → Account → "Pair the mobile
   app". It has 8 characters and is valid once, for 5 minutes. The
   `XXXX-XXXX-XXXX` code under "Add a device" is a different thing.
2. **Pair in FreeReps**: Settings → openGym, enter the instance URL
   (`https://…`), the code and **Import from**. The server redeems the code and
   keeps the token; it never reaches the browser.
3. **Sync runs every 30 minutes.** "Sync now" starts a run; Settings → Import
   Logs carries the outcome.

**Import from** has to lie after the last Hevy session: openGym's Hevy importer
copies the Hevy history into openGym, and FreeReps already holds it under source
Hevy. The form refuses an earlier day and suggests the earliest allowed one.

The token is a full sign-in to the openGym profile, including write access;
openGym has no scoped token. FreeReps only reads.

### Alpha Progression (CSV)

[Alpha Progression](https://alphaprogression.com) was the strength logger before
Hevy, and its CSV export is still the way to bring that history in: exercises,
sets, reps, weight and RIR. Its exercise names are mapped onto Hevy's catalog at
ingest, so one exercise keeps one identity across both sources.

Upload it under Settings → Import, or POST it to `/api/v1/ingest/alpha`.

The export carries a bare wall clock with no time zone, and the resulting
instant is part of a row's natural key. `ingest.session_timezone` in
`config.yaml` decides how that clock is read, and it has to be the same on every
host that imports the same export — reading one export in two zones stores every
session twice ([`archive/INCIDENTS.md`](archive/INCIDENTS.md), 2026-08-10).

The same setting decides which day a night belongs to when it is derived from
sleep stages: the day it ends on in that zone. The default is `Europe/Berlin`.

## Supported Metrics

124 metric names are on the allowlist. `GET /api/v1/metrics/available` returns
the list the running instance actually carries, with its display metadata; the
table below names the groups. Each user switches metrics off for their own
ingest in **Settings → Ingest**; a metric switched off is rejected from every
client and its stored rows are kept. The iOS app reads a subset of 38 types;
Health Auto Export sends what its automation selects.

| Category | Metrics |
|----------|---------|
| Cardiovascular | `heart_rate`, `resting_heart_rate`, `heart_rate_variability`, `heart_rate_recovery_one_minute`, `blood_oxygen_saturation`, `respiratory_rate`, `vo2_max`, `blood_pressure_systolic`, `blood_pressure_diastolic`, `blood_pressure_heart_rate`, `atrial_fibrillation_burden` |
| Sleep | `sleep_analysis`, `apple_sleeping_wrist_temperature` |
| Body | `weight_body_mass`, `body_mass_index`, `body_fat_percentage`, `fat_mass`, `lean_body_mass`, `muscle_mass`, `bone_mass`, `body_water`, `height` |
| Activity | `active_energy`, `basal_energy_burned`, `step_count`, `flights_climbed`, `apple_exercise_time`, `apple_stand_time`, `apple_move_time`, the four `distance_*` series |
| Strength | `strength_tonnage` — external load per session, derived from Hevy and Alpha sets |
| Oura | `oura_readiness_score`, `oura_sleep_score`, `oura_activity_score`, `oura_temperature_deviation`, `oura_stress_high`, `oura_recovery_high`, `oura_resilience`, `oura_cardiovascular_age` |
| Nutrition | 40 `dietary_*` series — macros, minerals, vitamins, caffeine, water |
| Clinical | `blood_glucose`, `blood_alcohol_content`, `forced_vital_capacity`, `forced_expiratory_volume_1`, `electrodermal_activity` |
| Environment | `environmental_audio_exposure`, `headphone_audio_exposure` |
| Cycling | `cycling_power`, `cycling_cadence`, `cycling_speed`, `cycling_functional_threshold_power` |
| Workouts | All types, with heart rate, routes and sets, deduped across sources |

Records that are not time series of a single number — ECG recordings,
audiograms, medications, vision prescriptions, State of Mind entries and raw
HealthKit category samples — are stored in their own tables and read through
their own endpoints and MCP tools.

## MCP Server

FreeReps exposes health data to Claude (and other LLMs) via the Model Context
Protocol, over two transports:

- **stdio**, for a client that starts the binary itself.
- **Streamable HTTP** at `/mcp`, served by the same HTTP server as the
  dashboard and behind the same authentication ([Access](#access)), so each
  user sees only their own data.

There is no SSE endpoint. `/mcp/sse` matches no route, so the request reaches
the dashboard handler and the response is HTML — which a client reports as a
protocol error rather than as a wrong URL.

**Tools (20):**

| Group | Tools |
|---|---|
| Metrics | `get_health_metrics`, `get_metric_stats`, `list_available_metrics`, `get_correlation`, `compare_periods` |
| Sleep | `get_sleep_data`, `get_sleep_summary` |
| Workouts | `get_workouts`, `get_workout_sets` |
| Strength | `get_strength_summary`, `get_strength_volume`, `get_strength_intensity`, `get_strength_1rm` |
| Clinical records | `get_ecg_recordings`, `get_audiograms`, `get_medications`, `get_vision_prescriptions` |
| Other samples | `get_activity_summaries`, `get_state_of_mind`, `get_category_samples` |

**Resources (3):** `daily_summary`, `recent_workouts`, `metric_catalog`

The running server is the authority on this list — ask it rather than this
table if the two disagree.

### stdio (Claude Code)

```bash
freereps --mcp -config config.yaml
```

Add to your Claude Code MCP config:

```json
{
  "mcpServers": {
    "freereps": {
      "command": "/path/to/freereps",
      "args": ["--mcp", "-config", "/path/to/config.yaml"]
    }
  }
}
```

### Streamable HTTP (remote clients)

`/mcp` speaks Streamable HTTP as soon as the server is running. A client that
can address an HTTP MCP endpoint needs nothing else — the URL is
`https://freereps.your-tailnet.ts.net/mcp`, and Tailscale authenticates the
request. With [application login](#access) the client sends a token with scope
`mcp` as `Authorization: Bearer <token>`.

For a client that only speaks stdio, [mcp-proxy](https://github.com/sparfenyuk/mcp-proxy)
bridges the two:

```bash
brew install mcp-proxy   # or: pip install mcp-proxy
```

```json
{
  "mcpServers": {
    "freereps": {
      "command": "mcp-proxy",
      "args": ["--transport", "streamablehttp", "https://freereps.your-tailnet.ts.net/mcp"]
    }
  }
}
```

No local FreeReps binary and no database access are needed on the client side.

## Alerts

An integration that stops delivering is the failure this project could not see:
the container is healthy, the dashboard answers, and a source simply writes no
more rows. FreeReps therefore reports that state itself, as a POST to an
[ntfy](https://ntfy.sh) topic.

The conditions are evaluated from `import_logs` rather than from inside the sync
loops, so a syncer that stopped running is covered as well:

| `monitor_id` | Condition |
|---|---|
| 9200 | the manual test from Settings → Alerts |
| 9201 | the Withings sync failed the configured number of times in a row |
| 9202 | the Oura sync failed the configured number of times in a row |
| 9203 | the Hevy sync failed the configured number of times in a row |
| 9204 | no Apple Health metric stored for longer than the silence threshold |
| 9205 | Health Auto Export delivers no workout for longer than the silence threshold; not applied while the iOS app delivers the workouts |
| 9206 / 9207 / 9208 | the Withings, Oura or Hevy sync keeps succeeding without storing a row for 7 days, 48 hours or 14 days |
| 9209 | the openGym sync failed the configured number of times in a row, including a run with a refused workout |
| 9210 | the openGym sync keeps succeeding without storing a new or changed workout for 14 days |
| 9211 | the Garmin sync failed the configured number of times in a row |
| 9212 | the Garmin API key expires within 14 days or has expired |

Two formats are available, chosen per deployment under Settings → Alerts.

**`ntfy`** (the default for a new deployment) is ntfy's own publishing format,
for a person subscribed to the topic in the ntfy app. The message is the body;
the title is `<service>: problem` or `<service>: resolved`; a problem is sent at
priority 4 with the tag `warning`, a resolution at priority 3 with
`white_check_mark`. The two Apple Health conditions are titled
`Apple Health data overdue: metrics|workouts` and
`Apple Health data received: metrics|workouts` instead, because they report the
age of the newest data from the phone while the server keeps answering. The body ends with the `monitor_id`, the reporting host and
the time the state began.

**`kuma-json`** follows Uptime Kuma's webhook shape, for a program reading the
topic; an existing Kuma consumer needs no second parser. The ntfy app shows
these messages as raw JSON:

```json
{
  "schema": 1,
  "monitor_id": 9201,
  "service": "freereps - withings sync",
  "status": 0,
  "hostname": "freereps",
  "monitor_type": "freereps",
  "since": "2026-09-20T11:18:08Z",
  "msg": "3 consecutive failed runs — user 2 since 2026-09-20T09:41:56Z: …"
}
```

`status` is `0` for a problem and `1` for its resolution. Four rules shape what
arrives:

- **One message per transition.** The state per condition is stored
  (`alert_state`), so a problem is reported when it starts and again when it
  clears — not on every check cycle.
- **A resolution always follows.** A condition that only ever sent `0` would
  leave a stale alert in whatever reads the topic.
- **A threshold sits in front of the channel.** The default is three consecutive
  failed runs of one source for one user, which at a 30-minute sync interval
  reports a real defect within two hours while a single DNS timeout stays out.
- **The state is written after the send succeeded.** An unreachable topic delays
  an alert; it does not swallow it.

Failures are counted per user, because a second user whose sync works would
otherwise mask a first user whose sync does not.

### Configuring it

Settings → **Alerts**: the topic URL, the format, the name to report as, the check interval,
the failure threshold, the silence threshold, and a button that posts a test
message on 9200 with `status: 1`. The values live in the database; the `alerts`
block in `config.yaml` seeds them on first start only, so a redeploy cannot
overwrite what was entered in the UI. There is one channel per instance, so with
[application login](#access) only an admin sees and changes it.

```yaml
alerts:
  enabled: false
  ntfy_url: "https://ntfy.example.com/freereps-alerts"
  format: "ntfy"         # or "kuma-json"
  hostname: "freereps"
  check_interval: "5m"
  failure_threshold: 3
  apple_silence: "36h"   # 0 turns the two Apple Health rules off
```

Reading the topic back is the quickest way to tell "FreeReps did not send" from
"the subscriber did not receive":

```bash
curl -s "https://ntfy.example.com/freereps-alerts/json?poll=1&since=10m"
```

## Tools

A server seeded with generated data, for a first look.

### Test server (demo mode)

Run a FreeReps server with demo data, for a first look or for testing an ingest path against a database that carries no real measurements:

**Using Docker (recommended)**

```bash
cd FreeReps/server
cp config.example.yaml config.yaml
# Set tailscale.enabled: false in config.yaml for local dev
[ -f .env ] || echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > .env

docker compose up -d db
docker compose run --rm --service-ports -e FREEREPS_DEMO=true app
```

**From source**

```bash
cd FreeReps/server
cp config.example.yaml config.yaml
# Set tailscale.enabled: false in config.yaml for local dev
[ -f .env ] || echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)" > .env
. ./.env

docker compose up -d db
cd web && npm ci && npm run build && cd ..
FREEREPS_DB_PASSWORD=$POSTGRES_PASSWORD go run ./cmd/freereps -config config.yaml -demo
```

With an `auth:` block that includes `methods: [password]`, set `FREEREPS_DEMO_PASSWORD` as well: the demo data belongs to user 1, and that variable gives it the login `demo` with that password. Without it no account can see the data.

This seeds the database with 90 days of generated health data — heart rate, sleep, workouts, activity rings and strength sessions with sets, reps and effort ratings. The data is deterministic and idempotent — restarting with `-demo` or `FREEREPS_DEMO=true` won't create duplicates.

The server will be available at `http://localhost:8080`. To tear down:

```bash
docker compose down -v
```

## API Reference

Every route below requires an authenticated caller ([Access](#access); a token
needs scope `api`) and answers for the calling user only. `/api/v1/version` is the exception — it answers without
an identity, so a health check needs no credentials.

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/api/v1/version` | GET | Build version (no identity required) |
| `/api/v1/me` | GET | Current user identity |
| `/api/v1/ingest/` | POST | Ingest health data JSON (Health Auto Export REST; the iOS app with `X-FreeReps-Client: freereps-ios`) |
| `/api/v1/sync-state` | GET | Where the calling client's stored data ends, per domain (see `server/specs/hae-rest-api.md`) |
| `/api/v1/ingest/alpha` | POST | Ingest Alpha Progression CSV |
| `/api/v1/import` | POST | Unified import (auto-detects format) |
| `/api/v1/metrics/latest` | GET | Latest value per metric |
| `/api/v1/metrics` | GET | Time-range metric query |
| `/api/v1/metrics/stats` | GET | Metric statistics (avg, min, max, stddev) |
| `/api/v1/metrics/available` | GET | Available metrics with display metadata |
| `/api/v1/metrics/visibility` | PUT | Save per-user metric visibility |
| `/api/v1/timeseries` | GET | Time-bucketed metric data |
| `/api/v1/correlation` | GET | Pearson r between two metrics |
| `/api/v1/allowlist` | GET | Metric allowlist, `enabled` resolved for the calling user |
| `/api/v1/metrics/enabled` | PUT | Save per-user ingest enablement |
| `/api/v1/sleep` | GET | Sleep sessions + stages |
| `/api/v1/nutrition` | GET | Calories and macronutrients per calendar day; takes `start` and `end` (`YYYY-MM-DD`) and `tz`, an IANA zone name |
| `/api/v1/workouts` | GET | Workout list with filters |
| `/api/v1/workouts/zones` | GET | Heart rate zone distribution |
| `/api/v1/workouts/{id}` | GET | Workout detail |
| `/api/v1/workouts/{id}/sets` | GET | Strength sets of a session |
| `/api/v1/training-metrics/rebuild` | POST | Recompute the derived training series |
| `/api/v1/ecg` | GET | ECG recordings |
| `/api/v1/audiograms` | GET | Audiograms |
| `/api/v1/activity-summaries` | GET | Daily activity ring totals |
| `/api/v1/medications` | GET | Medication records |
| `/api/v1/vision-prescriptions` | GET | Vision prescriptions |
| `/api/v1/state-of-mind` | GET | State of Mind entries |
| `/api/v1/category-samples` | GET | HealthKit category samples |
| `/api/v1/preferences/front-page-heroes` | PUT | The four numbers on the front page |
| `/api/v1/preferences/max-heart-rate` | GET/PUT | Maximum heart rate for the zone split |
| `/api/v1/preferences/units` | GET/PUT | Units of measure the dashboard shows; stored values and the other endpoints are not affected |
| `/api/v1/preferences/nutrition-page` | GET/PUT | Whether the dashboard lists the nutrition page |
| `/api/v1/preferences/birth-date` | GET/PUT | Date of birth, used to estimate the maximum when none is set |
| `/api/v1/source-priority` | GET/PUT | Source priority configuration |
| `/api/v1/source-priority/{category}` | DELETE | Remove one category's rule |
| `/api/v1/oura/status` | GET | Oura connection status |
| `/api/v1/oura/credentials` | PUT | Save Oura OAuth2 credentials |
| `/api/v1/oura/authorize` | POST | Start Oura OAuth2 flow |
| `/api/v1/oura/sync` | POST | Trigger manual Oura sync |
| `/api/v1/oura/disconnect` | DELETE | Remove Oura connection |
| `/api/v1/withings/status` | GET | Withings connection status |
| `/api/v1/withings/credentials` | PUT | Save Withings OAuth2 credentials |
| `/api/v1/withings/authorize` | POST | Start Withings OAuth2 flow |
| `/api/v1/withings/sync` | POST | Trigger manual Withings sync |
| `/api/v1/withings/disconnect` | DELETE | Remove Withings connection |
| `/api/v1/hevy/status` | GET | Hevy connection status |
| `/api/v1/hevy/credentials` | PUT | Save the Hevy API key and sync cutoff |
| `/api/v1/hevy/sync` | POST | Trigger manual Hevy sync |
| `/api/v1/hevy/disconnect` | DELETE | Remove the Hevy API key |
| `/api/v1/opengym/status` | GET | openGym connection status and the earliest allowed cutoff |
| `/api/v1/opengym/pair` | PUT | Redeem a pairing code and store the token and cutoff |
| `/api/v1/opengym/sync` | POST | Trigger manual openGym sync |
| `/api/v1/opengym/disconnect` | DELETE | Remove the openGym connection |
| `/api/v1/garmin/status` | GET | Garmin connection status, key expiry and activity counts |
| `/api/v1/garmin/credentials` | PUT | Save the Garmin API key and its expiry date |
| `/api/v1/garmin/sync` | POST | Trigger manual Garmin sync |
| `/api/v1/garmin/disconnect` | DELETE | Remove the Garmin API key |
| `/api/v1/alerts` | GET/PUT | Alert channel configuration and per-condition state |
| `/api/v1/alerts/test` | POST | Post a test message on `monitor_id` 9200 |
| `/api/v1/stats` | GET | Row counts and coverage per source |
| `/api/v1/import-logs` | GET | Recent ingest and sync runs |
| `/mcp` | POST/GET/DELETE | MCP over Streamable HTTP |

## Documents

| File | Holds |
|---|---|
| [`CLAUDE.md`](CLAUDE.md) | Conventions and gotchas for working in this repo. |
| [`ROADMAP.md`](ROADMAP.md) | Open work. |
| [`archive/DECISIONS.md`](archive/DECISIONS.md) | Decisions taken, with reasoning. |
| [`archive/INCIDENTS.md`](archive/INCIDENTS.md) | Postmortems. |
| [`server/specs/`](server/specs/) | Wire formats and payload shapes of the ingest sources. |
| [`app/README.md`](app/README.md) | The iOS companion app. |
| [`docs/mcp-server.md`](docs/mcp-server.md) | The MCP server in detail. |
| [`SECURITY.md`](SECURITY.md) | How to report a vulnerability privately. |

## Support

FreeReps is free and stays free. If it is useful to you, you can support its development through [GitHub Sponsors](https://github.com/sponsors/meltforce) or [Buy Me a Coffee](https://buymeacoffee.com/meltforce).

## License

[MIT](LICENSE)

