#!/usr/bin/env bash
# Test for scripts/codex-gate.sh. Runs in scripts/lint. It would catch a change
# to the upload path that skips the gate, and a review that is stale, still
# running, has open findings or was written by someone else but passes as clean.
set -uo pipefail
script="$(cd "$(dirname "$0")" && pwd)/codex-gate.sh"
fail=0

# expect <name> <want exit> <stdin> <arguments…>
expect() {
  local name=$1 want=$2 json=$3 rc
  shift 3
  "$script" "$@" <<<"$json" >/dev/null 2>&1
  rc=$?
  if [[ $rc -eq $want ]]; then
    echo "ok   $name"
  else
    echo "FAIL $name: exit $rc, want $want"
    fail=1
  fi
}

files() { jq -cn '$ARGS.positional | map({filename: .})' --args "$@"; }
# comment <user id> <sha> <status> <has_unresolved_findings>
comment() {
  jq -cn --argjson id "$1" --arg sha "$2" --arg st "$3" --argjson open "$4" '
    {code_review: {commit_sha: $sha, has_any_findings: $open, has_unresolved_findings: $open, status: $st},
     security_review: {commit_sha: null, status: null}} as $s
    | [{user: {id: $id}, body: "<!-- codex-pull-request-review-summary -->\n<!-- codex-review-state:v1 \($s | tojson) -->\n### Codex"}]'
}

expect "workflow is guarded"         0 "$(files README.md .github/workflows/ci.yml)" paths 2
expect "upload script is guarded"    0 "$(files tools/testflight/upload.sh)" paths 1
expect "export options are guarded"  0 "$(files app/ExportOptions.plist)" paths 1
expect "the gate guards itself"      0 "$(files scripts/codex-gate.sh)" paths 1
expect "file moved away is guarded"  0 '[{"filename":"x.sh","previous_filename":"tools/testflight/upload.sh"}]' paths 1
expect "server code is not guarded"  1 "$(files server/web.go app/FreeReps/App.swift)" paths 2
expect "failed API call does not pass" 2 null paths 1
expect "no answer does not pass"     2 "" paths 1
expect "missing page does not pass"   2 "$(files server/web.go)" paths 2

codex=199175422
expect "clean review of the head"    0 "$(comment $codex abc completed false)" verdict abc
expect "open findings"               1 "$(comment $codex abc completed true)" verdict abc
expect "review of an older commit"   2 "$(comment $codex old completed false)" verdict abc
expect "review still running"        2 "$(comment $codex abc running null)" verdict abc
expect "completed without a result"  2 "$(comment $codex abc completed null)" verdict abc
expect "marker by another author"    2 "$(comment 1 abc completed false)" verdict abc
expect "no comment"                  2 '[]' verdict abc
expect "unknown format"              2 "[{\"user\":{\"id\":$codex},\"body\":\"<!-- codex-review-state:v2 {} -->\"}]" verdict abc

exit $fail
