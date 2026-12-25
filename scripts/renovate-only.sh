#!/usr/bin/env bash
# Decides whether a pull request's diff touches dependency pins only. Reads
# the JSON array of GET /repos/{repo}/pulls/{pr}/files on stdin; exit 0 means
# dependency-only, exit 1 names the first file that is not.
#
# Dependency files: under server/ go.mod, go.sum, web/package.json,
# web/package-lock.json, Dockerfile and docker-compose.yml; e2e/package.json and
# e2e/package-lock.json; .node-version, compose*.yml / compose*.yaml at the root, and .github/workflows/*.yml where every changed line is a
# `uses: …@…`, a `version:` or an `image: …:<tag>` pin. In
# scripts/lib/common.sh it is the GOLANGCI_LINT_VERSION line. A file GitHub
# sends without a patch (too large, binary) counts as other.
#
# claude-review.yml runs this script from the base branch, after checking
# that the PR author and every commit author is renovate[bot].
set -euo pipefail

files=$(cat)
count=$(jq 'length' <<<"$files")
[[ "$count" -gt 0 ]] || { echo "no files"; exit 1; }

pin_line='^[+-][[:space:]]*(-[[:space:]]+)?(uses:[[:space:]]*[^[:space:]]+@[^[:space:]]+([[:space:]]+#.*)?|(go-|node-)?version:[[:space:]]*[^[:space:]]+|image:[[:space:]]*[^[:space:]]+:[^[:space:]]+)[[:space:]]*$'

# only_lines <index> <pattern>: GitHub sent a patch for the file and every
# changed line in it matches the pattern.
only_lines() {
  local changed
  jq -e ".[$1] | has(\"patch\")" >/dev/null <<<"$files" || return 1
  changed=$(jq -r ".[$1].patch" <<<"$files" | grep -E '^[+-]' | grep -vE '^(\+\+\+|---)( |$)' || true)
  [[ -n "$changed" ]] && ! grep -vqE "$2" <<<"$changed"
}

for i in $(seq 0 $((count - 1))); do
  name=$(jq -r ".[$i].filename" <<<"$files")
  status=$(jq -r ".[$i].status" <<<"$files")
  if [[ "$status" != modified ]]; then
    echo "$name is $status, not modified"
    exit 1
  fi
  case "$name" in
    server/go.mod | server/go.sum | server/web/package.json | server/web/package-lock.json | e2e/package.json | e2e/package-lock.json | server/Dockerfile | server/docker-compose.yml | .node-version) continue ;;
    compose*.yml | compose*.yaml)
      [[ "$name" != */* ]] && continue
      ;;
    .github/workflows/*.yml)
      [[ "${name#.github/workflows/}" != */* ]] && only_lines "$i" "$pin_line" && continue
      ;;
    scripts/lib/common.sh)
      only_lines "$i" '^[+-]GOLANGCI_LINT_VERSION=v[0-9]+(\.[0-9]+)*$' && continue
      ;;
  esac
  echo "$name is not a dependency pin"
  exit 1
done
echo "dependency files only ($count)"
