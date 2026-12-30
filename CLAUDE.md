# FreeReps

Self-hosted server for health data: ingest from Apple Health, Oura and
training loggers, storage in PostgreSQL/TimescaleDB, a web dashboard with
configurable correlations, and an MCP server. It computes no scores and does no
coaching, by decision.

Monorepo. `server/` holds the Go binary `freereps` with the web UI embedded;
`app/` holds the iOS companion. Build notes and wire-format specs are in
`server/CLAUDE.md` and `app/CLAUDE.md`, which load when working under those
paths; what you learn about building or running goes there, not here.

## Gotchas

- **The backend does not compile without `server/web/dist`** (`go:embed` in
  `server/web.go`). The scripts below create a stub.
- **A metric arriving from two sources needs a unit decision and a source
  filter.** Apple Health and Oura disagree on units and granularity, and a
  wrong mix raises no error.
- **Migrations are additive.** A rollback resets only the image, so the
  previous build runs on the new schema (`storage.RunMigrations` leaves a newer
  schema alone). `scripts/check-migrations.sh` rejects `DROP`, `TRUNCATE` and
  `DELETE`; an `UPDATE` that rescales stored values is not additive either,
  because the previous build reads the new values in the old unit.
- **A merge that touches `server/` deploys to production** (`smokey`) through
  `deploy.yml` and `pipeline-deploy` (homelab), which waits for `/healthz` to
  report the commit SHA and rolls back otherwise. The deployed compose file,
  `.env` and `config.yaml` belong to the homelab repo (`docker/stacks/freereps/`,
  catalog entry `stacks/freereps.yml`). `server/docker-compose.yml` is for local
  development, `server/compose.example.yml` is the public one.
- **This repo is public**, its Actions logs and issues included: no log line,
  address or health value from production goes into them.
- **The iOS app compiles only with Xcode 27**, on a Mac or in the check `ios`.
  A cloud session edits it and reads the result from CI. Uploads to App Store
  Connect run on a Mac (`app/CLAUDE.md`).

## Checks

`scripts/setup`, `scripts/test`, `scripts/lint` and `scripts/e2e` are the
checks; CI, the hooks in `.claude/settings.json` and sessions call only these.
Run `scripts/lint` and `scripts/test` before committing, `scripts/e2e` as well
for a change to startup, config, migrations, the Dockerfile or `server/web/`.
Where `docker build` fails (a cloud session), `E2E_NATIVE=1 scripts/e2e` runs it
without the image and without the upgrade test.

A new test carries a doc comment saying which failure it would catch.

## Git

GitHub `meltforce/FreeReps` is canonical. Work on a `claude/*` branch (Codex:
`codex/*`), open a PR from the template and enable auto-merge (squash) when
opening it; it merges once `test`, `lint`, `e2e`, `ios` and `review` are green.
A PR that touches `.github/` or the TestFlight upload path also needs `codex`, a
clean Codex review of its head commit (`scripts/codex-gate.sh`).
No push to `main`. Stage paths explicitly, never `git add -A`. A parallel
session on the same machine works in a git worktree of its own.

A PR has to be up to date with `main` before it merges, because two branches
can add the same migration number and each pass alone. Auto-merge does not
update a branch: after another PR has merged, run
`gh pr update-branch <number>`, and renumber the migration if `lint` asks for
it.

Every push to such a branch is deployed to the preview
(https://knox.coydog-fence.ts.net:8094/, tailnet only, demo data, database
recreated each time); the result is a comment on the PR and in
`gh run list --workflow preview.yml`. Once the preview of a push is live, write
its URL into the chat with what to look at there, and remind the owner to check
it before the PR merges.

A PR that needs a new variable, config key or volume in production names it in
the PR text; without it the health check fails and the deploy rolls back. Roll
back further with `gh workflow run deploy.yml -f sha=<earlier main sha>`.

A PR from a fork gets no secrets, so `review` stays red on it. Before its change
is taken over into a branch of this repo, where it does get them, read the diff
of `.github/`, `.claude/`, `scripts/`, `e2e/`, the Dockerfile and both
`package.json` files.

A release is a tag `X.Y.Z` on `main` with notes in
`.github/release-notes/X.Y.Z.md`; `release.yml` publishes the public image.

## Handoffs

A cloud session that cannot finish a task itself (it needs the tailnet, the
homelab repo or production) proposes a handoff to the owner: an issue in the
private repo `meltforce/handoffs`, whose `AGENTS.md` holds the protocol. This
repo is public, so the content goes into no issue, PR or commit here. In Claude
Code, attach that repo only after the work is verified and pushed: a second
repo stops the hooks and permission rules in `.claude/settings.json` from
loading.

## Documents

Do not write documentation that restates the code. Reasoning goes into the
commit message, or into a comment next to the code when a later reader would
otherwise undo the change. Everything written into the repo is English.
