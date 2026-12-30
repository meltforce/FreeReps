#!/usr/bin/env bash
# Test for server/docker-compose.yml. Runs in the lint check. Renders the file
# with made-up values and starts nothing. Catches a fixed or optional database
# password, and a port published beyond loopback: the server treats every
# request as user 1 when neither Tailscale nor application login is on.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
unset POSTGRES_PASSWORD FREEREPS_HTTP_BIND
fail=0

render() { # render [VAR=value...]: the file as JSON, without a developer's .env
  env "$@" docker compose --env-file /dev/null -f server/docker-compose.yml config --format json
}

check() { # check <name> <command...>
  local name=$1; shift
  if "$@" >/dev/null 2>&1; then echo "ok   $name"; else echo "FAIL $name"; fail=1; fi
}

out=$(render POSTGRES_PASSWORD=made-up) || exit 1
hosts() { jq -c '[.services[].ports[]?.host_ip] | unique' <<<"$1"; }

no_password=$(render 2>&1); rc=$?
check "no password: refuses to start" test "$rc" -ne 0
check "no password: names the variable" grep -q "Set POSTGRES_PASSWORD" <<<"$no_password"
check "database gets the password" jq -e '.services.db.environment.POSTGRES_PASSWORD == "made-up"' <<<"$out"
check "server gets the password" jq -e '.services.app.environment.FREEREPS_DB_PASSWORD == "made-up"' <<<"$out"
check "ports on loopback only" test "$(hosts "$out")" = '["127.0.0.1"]'

out=$(render POSTGRES_PASSWORD=made-up FREEREPS_HTTP_BIND=192.0.2.1)
check "bind address moves the server" jq -e '.services.app.ports[0].host_ip == "192.0.2.1"' <<<"$out"
check "bind address leaves the database" jq -e '.services.db.ports[0].host_ip == "127.0.0.1"' <<<"$out"

exit $fail
