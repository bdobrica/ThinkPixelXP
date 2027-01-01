#!/usr/bin/env bash
set -euo pipefail

# Only this script's disposable server is stopped; its tmpfs contains synthetic data.
test_container=$(docker run --rm -d --tmpfs /data \
  -v "$PWD/deploy/nats/development.conf:/etc/nats/xp.conf:ro" \
  -p 127.0.0.1::4222 nats:2.14.6-alpine -c /etc/nats/xp.conf)
if [[ ! "$test_container" =~ ^[a-f0-9]{64}$ ]]; then
  exit 1
fi
trap 'docker stop "$test_container" >/dev/null' EXIT
test_port=$(docker port "$test_container" 4222/tcp)
test_port=${test_port##*:}
if [[ ! "$test_port" =~ ^[0-9]+$ ]]; then
  exit 1
fi
XP_TEST_NATS_URL="nats://127.0.0.1:$test_port" \
  go test -race -count=1 -v ./backbone/natsjs ./breakers/natsjs
XP_TEST_NATS_URL="nats://127.0.0.1:$test_port" \
  go test -race -count=1 -run '^TestSharedServingBreakerQuickStart$' -v ./shadow/integration
