#!/usr/bin/env bash
# Decides whether a pull request may pass the check `codex`. TestFlight uploads
# run from main without a click, so a change to what runs beside the App Store
# Connect key needs a clean Codex review of exactly the commit that merges.
#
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

case "${1:-}" in
  paths)
    rc=$(jq -r --argjson count "${2:?count}" 'if length == 0 or length != $count then 2
      elif any(.[] | .filename, .previous_filename // empty;
        startswith(".github/") or startswith("tools/testflight/")
        or . == "app/ExportOptions.plist" or . == "scripts/codex-gate.sh") then 0
      else 1 end') || exit 2
    exit "${rc:-2}"
    ;;
  verdict)
    state=$(jq -r --argjson id "$codex_id" '[.[] | select(.user.id == $id) | .body
      | capture("<!-- codex-review-state:v1 (?<s>\\{.*?\\}) -->").s] | last // empty')
    [[ -n "$state" ]] || exit 2
    rc=$(jq -r --arg sha "${2:?sha}" '.code_review
      | if .commit_sha != $sha or .status != "completed" then 2
        elif .has_unresolved_findings == false then 0
        elif .has_unresolved_findings == true then 1
        else 2 end' <<<"$state") || exit 2
    exit "$rc"
    ;;
  *)
    echo "usage: codex-gate.sh paths <count> | verdict <sha>" >&2
    exit 64
    ;;
esac
