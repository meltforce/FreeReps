#!/usr/bin/env bash
# Decides whether a pull request may pass the check `codex`. TestFlight uploads
# run from main without a click, so a change to what runs beside the App Store
# Connect key needs a clean Codex review of exactly the commit that merges.
#
#   scripts/codex-gate.sh check             the whole check, as codex-gate.yml runs it
#     REPO, PR, HEAD_SHA and DRAFT describe the pull request; waits for the review
#   scripts/codex-gate.sh paths <count>    stdin: JSON array of GET /pulls/{n}/files
#     exit 0: the diff touches the upload path; exit 1: it does not;
#     anything else: the list does not hold <count> files (a page failed, or the
#     API's limit of 3000 was hit), which must not pass
#   scripts/codex-gate.sh verdict <sha>    stdin: JSON array of GET /issues/{n}/comments
#     exit 0: clean review of <sha>; exit 1: open findings; exit 2: none yet
#
# All of .github/ counts, because any workflow on main can name the environment
# `testflight`.
#
# The verdict is a hidden, undocumented marker in the comment Codex keeps on
# the pull request. If its format changes, the answer stays 2 and the check
# fails.
set -euo pipefail

codex_id=199175422 # chatgpt-codex-connector[bot]

# fetch <file> <list path>: every page or a failure. Piping gh into jq would let
# the pages before a failed one pass for the whole list.
fetch() {
  gh api "$2?per_page=100" --paginate >"$1.pages" && jq -s add "$1.pages" >"$1"
}

check() {
  local count rc
  work=$(mktemp -d) # global, the exit trap needs it
  trap 'rm -rf -- "$work"' EXIT

  if ! count=$(gh api "repos/$REPO/pulls/$PR" --jq .changed_files) \
    || ! fetch "$work/files" "repos/$REPO/pulls/$PR/files"; then
    echo "::error::Could not read the changed files."
    return 1
  fi
  rc=0
  "$0" paths "$count" <"$work/files" || rc=$?
  case $rc in
    0) ;;
    1) echo "The upload path is unchanged; no Codex review needed."; return 0 ;;
    *) echo "::error::The list of changed files is incomplete."; return 1 ;;
  esac
  if [[ "$DRAFT" == true ]]; then
    echo "::error::Changes the upload path. Codex reviews it once the PR is marked ready."
    return 1
  fi
  for _ in $(seq "${CODEX_GATE_TRIES:-50}"); do
    rc=2
    if fetch "$work/comments" "repos/$REPO/issues/$PR/comments"; then
      rc=0
      "$0" verdict "$HEAD_SHA" <"$work/comments" || rc=$?
    fi
    case $rc in
      0) echo "Codex reviewed $HEAD_SHA without open findings."; return 0 ;;
      1) echo "::error::Codex has open findings on $HEAD_SHA."; return 1 ;;
    esac
    sleep "${CODEX_GATE_PAUSE:-30}"
  done
  echo "::error::No Codex review of $HEAD_SHA. Comment '@codex review', then re-run this check."
  return 1
}

case "${1:-}" in
  check) check ;;
  paths)
    rc=$(jq -r --argjson count "${2:?count}" 'if length == 0 or length != $count then 2
      elif any(.[] | .filename, .previous_filename // empty;
        startswith(".github/") or startswith("tools/testflight/")
        or . == "app/ExportOptions.plist" or . == "scripts/codex-gate.sh") then 0
      else 1 end') || exit 2
    exit "${rc:-2}"
    ;;
  verdict)
    # The newest summary counts, whatever its version, so that an older clean one
    # does not answer for a newer one this cannot read.
    state=$(jq -r --argjson id "$codex_id" '[.[]
      | select(.user.id == $id and (.body | contains("<!-- codex-review-state:"))) | .body]
      | last // "" | capture("<!-- codex-review-state:v1 (?<s>\\{.*?\\}) -->").s') || exit 2
    [[ -n "$state" ]] || exit 2
    rc=$(jq -r --arg sha "${2:?sha}" '.code_review
      | if .commit_sha != $sha or .status != "completed" then 2
        elif .has_unresolved_findings == false then 0
        elif .has_unresolved_findings == true then 1
        else 2 end' <<<"$state") || exit 2
    exit "$rc"
    ;;
  *)
    echo "usage: codex-gate.sh check | paths <count> | verdict <sha>" >&2
    exit 64
    ;;
esac
