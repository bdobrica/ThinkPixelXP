#!/usr/bin/env bash
set -euo pipefail

# Validate exactly the development configuration before applying test-only logs.
docker run --rm \
  -v "$PWD/deploy/otel/development.yaml:/etc/otelcol/development.yaml:ro" \
  otel/opentelemetry-collector:0.145.0 validate --config=/etc/otelcol/development.yaml

# Only this disposable container receives synthetic spans. Detailed diagnostics
# never become the development default. No persistent volume is created.
test_container=$(docker run --rm -d --memory=256m \
  -v "$PWD/deploy/otel/development.yaml:/etc/otelcol/development.yaml:ro" \
  -p 127.0.0.1::4318 otel/opentelemetry-collector:0.145.0 \
  --config=/etc/otelcol/development.yaml \
  --config='yaml:exporters::debug::verbosity: detailed' \
  --config='yaml:service::telemetry::logs::level: info')
if [[ ! "$test_container" =~ ^[a-f0-9]{64}$ ]]; then exit 1; fi
trap 'docker stop "$test_container" >/dev/null' EXIT
test_port=$(docker port "$test_container" 4318/tcp)
test_port=${test_port##*:}
if [[ ! "$test_port" =~ ^[0-9]+$ ]]; then exit 1; fi
XP_TEST_OTEL_URL="http://127.0.0.1:$test_port" \
  go test -race -count=1 -v ./sdk/go/telemetry -run '^TestCollectorOTLP$'

# Export completion proves receipt; debug output also proves traversal of the
# actual batch/export pipeline. Wait at most 15 seconds for that async boundary.
for attempt in {1..15}; do
  test_logs=$(docker logs "$test_container" 2>&1)
  if [[ "$test_logs" == *'experiment.assignment_id: Str(assignment-001)'* &&
        "$test_logs" == *'workflow_instance.id: Str(workflow-001)'* &&
        "$test_logs" == *'experiment.version: Int(1)'* &&
        "$test_logs" == *'xp-collector-synthetic'* ]]; then
    echo 'Collector exported synthetic XP attributes successfully.'
    exit 0
  fi
  sleep 1
done
echo 'Collector did not export the expected synthetic attributes.' >&2
exit 1
