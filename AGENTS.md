The instructions for this repository are in [`CLAUDE.md`](CLAUDE.md). Read it
before any work and follow it.

`.claude/settings.json` runs these steps for Claude Code; any other agent runs
them itself:

- `scripts/setup` at the start of a session,
- `scripts/lint` and `scripts/test` before every commit,
- no push to `main` and no force push.

Codex branches are named `codex/<topic>`; other names get no preview.
