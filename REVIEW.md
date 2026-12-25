# Review rules

The review workflow reads this file from `main`. Nobody else reads the code
before it reaches production, so the verdict is the last judgement on it.

## Verdict

`request_changes` when any of these holds; otherwise `approve`.

1. **An acceptance criterion has no test**, or its test does not exercise
   what the criterion states. The PR text lists the criteria; a criterion
   without a matching test is a blocker.
2. **The PR text claims test output it does not show**, or the shown output
   does not come from the tests the PR names.
3. **A migration is not additive.** The previous image must start against the
   new schema: no dropped or renamed column or table, no new `NOT NULL`
   column without a default, no changed type the old code cannot read. An
   `UPDATE` that rescales or re-labels stored values counts as not additive.
4. **A new environment variable, config key, volume or port is needed but
   not named in the PR text.** The production compose file and `config.yaml`
   live in the homelab repo and change only when the PR says so.
5. **`/healthz` stops reporting the build SHA**, answers before the
   migrations ran, or needs a login, or startup gains a network call before the
   HTTP listener other than the database and tsnet (`main()` in
   `server/cmd/freereps/main.go`).
6. **A check is weakened**: a test deleted or skipped without a replacement,
   anything under `scripts/` that a check runs, the hooks or deny rules in
   `.claude/settings.json`, or anything under `.github/` loosened.
7. **A secret, token, password or real health value is committed**, or logged.
   The repo, its Actions logs and its issues are public.
8. **The change is a correctness bug you can name**: a code path that returns
   a wrong result, leaks a resource, or ignores an error the caller depends on.

9. **A metric can arrive in a second unit or from a second source** without a
   conversion and a source filter. A wrong mix raises no error.

Style, naming and structure preferences are not blockers. Mention them in the
summary if they matter; do not request changes for them.

## Dependency updates

A PR opened by `renovate[bot]`, whose commits are all by `renovate[bot]` and
whose diff touches only `go.mod`, `go.sum`, `web/package.json`,
`web/package-lock.json`, `Dockerfile`, `docker-compose.yml` (all under
`server/`), `package.json` and `package-lock.json` in `e2e/`, `.node-version`,
`compose*.y*ml` at the root, or `uses:`, `version:` and `image:` pins in
`.github/workflows/*.yml`, or the `GOLANGCI_LINT_VERSION` line in
`scripts/lib/common.sh`, passes the `review` check without a Claude run
(`scripts/renovate-only.sh`, from `main`). `test`, `lint`, `e2e` and `ios`
still gate it. Any other file in the diff, or a commit by anyone else, brings the
normal review.

## Summary

The owner reads the summary, not the diff. Write it in plain language:

- what the PR changes, in one or two sentences, as the user of the app sees it
- the verdict and, for `request_changes`, each blocker with file and line and
  what would resolve it
- anything the owner has to do outside this repo (a new variable or config key
  in the homelab repo, a manual database step)
