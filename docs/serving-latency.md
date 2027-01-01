# Serving latency and cost by experiment arm

Open a published iteration in [Experiment overview](experiments.md). **Serving
latency and cost** shows mean runtime duration in milliseconds, total measured
cost in USD micros, and an execution count for each measurement. Each count
covers completed executions with a retained measurement of that kind. A dash
with zero measurements means the value is unavailable. Reload the iteration to
see newly retained receipts.

## Quick start

From the repository root, use Bash, Go 1.26+, Python 3, curl, and a disposable
PostgreSQL database supplied through `XP_DATABASE_URL`. Set `XP_LISTEN` to a free
loopback address if port 8080 is in use.

```sh
set -euo pipefail
umask 077
dir=$(mktemp -d)
trap 'if [[ -n ${xp_pid:-} ]]; then kill "$xp_pid" 2>/dev/null || true; wait "$xp_pid" || true; fi; rm -rf "$dir"' EXIT
export XP_LISTEN="${XP_LISTEN:-127.0.0.1:8080}" XP_ALLOW_LOOPBACK_HTTP=1
export XP_ARTIFACT_BACKEND=directory XP_ARTIFACT_ROOT="$dir/artifacts"
export XP_CREDENTIALS_FILE="$dir/credentials.json"
unset XP_ANALYSIS_PLAN_FILE XP_ANALYSIS_PROJECTION_FILE
go build -o "$dir/" ./cmd/xp-control ./cmd/xp-shadow
python3 tools/serving-latency-fixture.py prepare "$dir"
"$dir/xp-control" migrate
"$dir/xp-control" > "$dir/control.log" 2>&1 &
xp_pid=$!
origin="http://$XP_LISTEN"
api="$origin/v1/organizations/org-demo/projects/project-demo/environments/test"
curl -fsS --retry 20 --retry-connrefused --retry-delay 1 -X PUT -H "@$dir/publisher.header" "$api"
python3 tools/serving-latency-fixture.py run "$dir" "$origin" "$api"
printf '\nOpen %s/experiments and use the read token in %s/reader\n' "$origin" "$dir"
```

Keep the shell open. On `/experiments`, enter `org-demo`, `project-demo`, and
`test`, paste the read token, and select **Load experiments**. Choose **Support
A/B** and open **Iteration 1**. The measurements remain available after both
serving lanes exit.

| Arm | Mean latency | Latency executions | Total cost | Cost executions |
| --- | ---: | ---: | ---: | ---: |
| Control (A) | 400 ms | 1 | 10 USD micros | 1 |
| Candidate (B) | 650 ms | 1 | 25 USD micros | 1 |

Iteration 2 has zero measurements. The external runtime fixture serves one
request per arm through the normal `xp-shadow` endpoint. It reserves 30 USD
micros per execution and reports actual costs of 10 and 25 under a cap of 40.

Run the browser acceptance check with `make verify-experiment-browser` using
Docker, Chromium, and Node.js.

## Enable collection

Apply `xp-control migrate` and upgrade the control plane before enabling cost
publication. Add a scoped entry to `XP_CREDENTIALS_FILE` with
`serving_latency_write: true`, an actor ID, and a dedicated bearer token. Omit `write` for this entry. Save that token in a
separate protected file and set `serving_latency_token_file` in the
[protected owner configuration](breakers.md#protected-lane-configuration).
Collection uses the configured registry origin and the owner's
`request_timeout` and `max_in_flight` settings. Set
`serving_latency_schema_version` to `"1.1.0"` in the same owner configuration
to publish measured cost alongside duration. The default `"1.0.0"` publishes
duration only and works with older control planes. Existing duration records
continue to contribute to the latency count.

Use the published snapshot and eligibility artifact for the intended iteration.
For more than one protected variant lane in that iteration, use a shared
eligibility allowlist and bind a separate approved subject through each lane's
`breaker.subject_file`. See the [protected serving contract](contracts/breakers.md#protected-serving-lane)
for the file shapes and credential requirements.

Publication is best effort. If the receiver is unavailable or the owner's
publication slots are full, serving continues and the owner logs the delivery
failure. The panel reflects the receipts XP retained. Statistical readiness
continues to come from the ledger preview.
