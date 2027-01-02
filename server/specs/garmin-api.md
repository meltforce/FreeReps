# Garmin Personal API — Wire Format and Rules

Garmin's official API for reading one's own Garmin Connect data, available since
October 2026. The paths and headers below were taken from Garmin's published
client material on 2026-12-30. **None of it has been checked against a live
account yet**; the open points are listed at the end.

## Overview

- Base URL: `https://personal.connectapi.garmin.com`
- The user creates a key at
  <https://connect.garmin.com/app/settings/personalApiToken> with a lifetime of
  30, 90 or 180 days or one year. There is no renewal and no endpoint that
  reports the expiry, so FreeReps asks for the date.
- Read-only, for personal use, one key per user.
- Rate limits exist without a published figure. FreeReps sends one request per
  second, waits out a 429 (`Retry-After`, at most 15 minutes, else one minute) up
  to three times and then ends the cycle; the next one resumes.

## Endpoints FreeReps uses

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/personalapitoken-service/personal-api/personal-api-key/token` | Exchange the key for a token |
| `GET` | `/activitylist-service/activities/search/activities` | List activities |
| `GET` | `/download-service/files/activity/{activityId}` | Original file |

**Token.** Header `Authorization: ApiKey <key>`. The response body is the bare
JWT as plain text, valid for up to 24 hours; the lifetime is read from its `exp`
claim. The other calls send `Authorization: Bearer <token>`.

**List.** Query: `start` (offset), `limit`, `activityType=running`, `startDate`
(`YYYY-MM-DD`). The response is a JSON array; only `activityId` is read. An empty
array ends the paging. A short page does not, and an empty body or `null` is an
error.

**File.** A ZIP archive with the original upload. An archive without a `.fit`
entry (a manual entry, a GPX or TCX upload) is recorded as skipped.

## Rules

- An activity is a run if the file holds exactly one session of sport `running`.
  Multisport files are skipped.
- A run and a stored workout named `Running` are the same when they overlap by at
  least 80 % of the longer one. The stored workout then keeps its values, and
  gains missing summary values and a missing route. Its heart rate is replaced
  only when it has fewer than one sample per 90 seconds.
- Every source takes a per-user lock while it looks for the run and stores it, so
  that simultaneous imports do not both store it.
- `garmin_activities.has_hr` and `has_route` mark a series as Garmin's. Other
  sources add no points to it, because two recordings interleaved by time give a
  zigzag route and a doubled heart rate.
- When the Apple Health or Oura copy arrives after the Garmin run, it gets no row,
  also when that run was added to the workout of the other of the two.
- A defective file is tried in three cycles, a server error in 48. Three server
  errors in a row end the cycle, so that an outage does not use up the attempts.
- Garmin Connect is the source only once: later edits and deletions there are not
  carried over.

## Not verified

- Whether `activityType=running` includes the subtypes (trail, treadmill, track).
- The fields of a list entry apart from `activityId`.
- The largest `limit`, and how far back the list reaches.
