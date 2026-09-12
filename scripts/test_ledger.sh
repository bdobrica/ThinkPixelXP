#!/usr/bin/env bash
set -euo pipefail

# Only explicitly owned disposable containers are stopped; no development volumes.
ledger_postgres=$(docker run --rm -d -e POSTGRES_HOST_AUTH_METHOD=trust \
  -e POSTGRES_DB=xp_control_test -p 127.0.0.1::5432 postgres:16.13-alpine)
if [[ ! "$ledger_postgres" =~ ^[a-f0-9]{64}$ ]]; then exit 1; fi
ledger_nats=""
cleanup() {
  if [[ "$ledger_nats" =~ ^[a-f0-9]{64}$ ]]; then docker stop "$ledger_nats" >/dev/null; fi
  docker stop "$ledger_postgres" >/dev/null
}
trap cleanup EXIT
ledger_nats=$(docker run --rm -d --tmpfs /data \
  -v "$PWD/deploy/nats/development.conf:/etc/nats/xp.conf:ro" \
  -p 127.0.0.1::4222 nats:2.14.6-alpine -c /etc/nats/xp.conf)
if [[ ! "$ledger_nats" =~ ^[a-f0-9]{64}$ ]]; then exit 1; fi
for attempt in {1..30}; do
  if docker exec "$ledger_postgres" pg_isready -U postgres -d xp_control_test >/dev/null 2>&1; then break; fi
  sleep 1
done
ledger_pg_port=$(docker port "$ledger_postgres" 5432/tcp)
ledger_pg_port=${ledger_pg_port##*:}
ledger_nats_port=$(docker port "$ledger_nats" 4222/tcp)
ledger_nats_port=${ledger_nats_port##*:}
if [[ ! "$ledger_pg_port" =~ ^[0-9]+$ || ! "$ledger_nats_port" =~ ^[0-9]+$ ]]; then exit 1; fi
XP_TEST_DATABASE_URL="postgres://postgres@127.0.0.1:$ledger_pg_port/xp_control_test?sslmode=disable" \
  XP_TEST_NATS_URL="nats://127.0.0.1:$ledger_nats_port" \
  go test -race -count=1 -v ./ledger/integration
