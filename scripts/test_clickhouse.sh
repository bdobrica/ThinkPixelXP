#!/usr/bin/env bash
set -euo pipefail

analytics_container=$(docker run --rm -d --memory=2g \
  -e CLICKHOUSE_DB=xp_analytics_test -e CLICKHOUSE_SKIP_USER_SETUP=1 \
  -v "$PWD/deploy/clickhouse/development.xml:/etc/clickhouse-server/config.d/xp.xml:ro" \
  -p 127.0.0.1::8123 clickhouse/clickhouse-server:25.8.8.26)
if [[ ! "$analytics_container" =~ ^[a-f0-9]{64}$ ]]; then exit 1; fi
trap 'docker stop "$analytics_container" >/dev/null' EXIT
analytics_port=$(docker port "$analytics_container" 8123/tcp)
analytics_port=${analytics_port##*:}
if [[ ! "$analytics_port" =~ ^[0-9]+$ ]]; then exit 1; fi
export XP_TEST_CLICKHOUSE_URL="http://127.0.0.1:$analytics_port"
analytics_ready=0
for attempt in {1..30}; do
  if curl --fail --silent --data-binary 'SELECT 1' "$XP_TEST_CLICKHOUSE_URL/?database=xp_analytics_test" >/dev/null 2>&1; then analytics_ready=1; break; fi
  sleep 1
done
if [[ "$analytics_ready" != 1 ]]; then echo 'ClickHouse test server did not become ready.' >&2; exit 1; fi
go test -race -count=1 -v ./analytics/...
# Reuse the published registry → JetStream → ledger path with this optional sink.
bash scripts/test_ledger.sh
