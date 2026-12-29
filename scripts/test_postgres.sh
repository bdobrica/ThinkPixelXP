#!/usr/bin/env bash
set -euo pipefail

# This script creates and removes only its own disposable, loopback-only database.
test_container=$(docker run --rm -d -e POSTGRES_HOST_AUTH_METHOD=trust \
  -e POSTGRES_DB=xp_control_test -p 127.0.0.1::5432 postgres:16.13-alpine)
if [[ ! "$test_container" =~ ^[a-f0-9]{64}$ ]]; then
  exit 1
fi
trap 'docker stop "$test_container" >/dev/null' EXIT
for attempt in {1..30}; do
  if docker exec "$test_container" pg_isready -U postgres -d xp_control_test >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
test_port=$(docker port "$test_container" 5432/tcp)
test_port=${test_port##*:}
if [[ ! "$test_port" =~ ^[0-9]+$ ]]; then
  exit 1
fi
if (( $# == 0 )); then
  set -- ./controlplane/postgres
fi
XP_TEST_DATABASE_URL="postgres://postgres@127.0.0.1:$test_port/xp_control_test?sslmode=disable" \
  go test -race -count=1 -v "$@"
