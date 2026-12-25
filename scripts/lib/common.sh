# shellcheck shell=bash
# Sourced by scripts/test, scripts/lint and scripts/e2e. Not executable.

cd "$(dirname "${BASH_SOURCE[0]}")/../.." || exit 1

# Docker Desktop on macOS installs its CLI here without adding it to PATH.
if ! command -v docker >/dev/null 2>&1 && [[ -x /Applications/Docker.app/Contents/Resources/bin/docker ]]; then
  PATH="/Applications/Docker.app/Contents/Resources/bin:$PATH"
fi

# server/web.go embeds web/dist, which is generated; Go does not compile
# without it.
ensure_web_dist() {
  if [[ ! -d server/web/dist ]]; then
    mkdir -p server/web/dist
    touch server/web/dist/.gitkeep
  fi
}

# npm ci when node_modules is missing or older than the lockfile.
ensure_npm_deps() {
  if [[ ! -f server/web/node_modules/.package-lock.json || server/web/package-lock.json -nt server/web/node_modules/.package-lock.json ]]; then
    (cd server/web && npm ci --no-audit --no-fund --loglevel=error)
  fi
}

is_ci() { [[ "${CI:-}" == "true" ]]; }

# golangci-lint, built by scripts/setup and run by scripts/lint. ci.yml and
# deploy.yml install the same version as a prebuilt binary.
GOLANGCI_LINT_VERSION=v2.16.0

# golangci_lint_dir: the directory scripts/setup builds golangci-lint into for
# the go that runs in server/. golangci-lint refuses a module newer than its
# build, and one directory per go version lets worktrees on different go
# versions each keep their build instead of replacing one shared binary.
golangci_lint_dir() {
  echo "${XDG_CACHE_HOME:-$HOME/.cache}/freereps/golangci-lint/${GOLANGCI_LINT_VERSION}-$(cd server && go env GOVERSION)"
}

step() { printf '\n==> %s\n' "$*"; }

# playwright <args>: the Playwright CLI of e2e/, with browsers in Playwright's
# default cache. A cloud session presets PLAYWRIGHT_BROWSERS_PATH to a browser
# build that need not match e2e/'s Playwright version, and
# PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD, which would keep the matching one out.
playwright() {
  (cd e2e && env -u PLAYWRIGHT_BROWSERS_PATH -u PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD \
    ./node_modules/.bin/playwright "$@")
}

# ensure_playwright: e2e/'s npm dependencies and the Chromium build of its
# Playwright version. --with-deps installs the system libraries Chromium needs
# with apt-get, through sudo when not root; it runs only as root (a cloud
# session) and in CI. A Linux workstation installs them once with
# `(cd e2e && npx playwright install-deps chromium)`.
ensure_playwright() {
  if [[ ! -f e2e/node_modules/.package-lock.json || e2e/package-lock.json -nt e2e/node_modules/.package-lock.json ]]; then
    (cd e2e && npm ci --no-audit --no-fund --loglevel=error)
  fi
  if [[ "$(uname -s)" == Linux ]] && { [[ "$(id -u)" == 0 ]] || is_ci; }; then
    playwright install --with-deps chromium
  else
    playwright install chromium
  fi
}
