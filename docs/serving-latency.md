# Serving outcomes, latency, and cost by experiment arm

Open a published iteration in [Experiment overview](experiments.md). **Serving
outcomes** shows completed and failed executions for each arm. The failure
rate is failed executions divided by all retained, explicitly reported outcomes.
**Serving latency and cost** shows the mean duration and total measured cost
of completed executions, with a count for each measurement. A dash means
there are no measurements to compute the value. Reload the iteration to see
newly retained receipts.

Select an arm's completed or failed count to see retained execution IDs.
Select **Open runtime trace** to open the recorded span in Jaeger. When XP
has the IDs and no configured trace backend, the panel shows the IDs for manual
lookup. **Trace unavailable** means the receipt has no recorded span.

## Quick start

From the repository root, use Bash, Go 1.26+, Python 3, curl, and a disposable
PostgreSQL database supplied through `XP_DATABASE_URL`. Set `XP_LISTEN` to a free
loopback address if port 8080 is in use.

```sh
set -euo pipefail
umask 077
dir=$(mktemp -d)
trap 'for pid in ${xp_pid:-} ${trace_pid:-}; do kill "$pid" 2>/dev/null || true; wait "$pid" || true; done; rm -rf "$dir"' EXIT
export XP_LISTEN="${XP_LISTEN:-127.0.0.1:8080}" XP_ALLOW_LOOPBACK_HTTP=1
export XP_ARTIFACT_BACKEND=directory XP_ARTIFACT_ROOT="$dir/artifacts"
export XP_CREDENTIALS_FILE="$dir/credentials.json"
unset XP_ANALYSIS_PLAN_FILE XP_ANALYSIS_PROJECTION_FILE
go build -o "$dir/" ./cmd/xp-control ./cmd/xp-shadow
python3 tools/serving-latency-fixture.py prepare "$dir"
python3 tools/serving-latency-fixture.py traces "$dir" &
trace_pid=$!
for attempt in {1..50}; do
  [[ -s "$dir/trace-ui-url" ]] && break
  kill -0 "$trace_pid"
  sleep 0.1
done
XP_SERVING_TRACE_UI_URL="$(cat "$dir/trace-ui-url")"
export XP_SERVING_TRACE_UI_URL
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

| Arm | Completed | Failed | Failure rate |
| --- | ---: | ---: | ---: |
| Control (A) | 1 | 0 | 0% (0 of 1) |
| Candidate (B) | 0 | 1 | 100% (1 of 1) |

The quick start sends one request per arm through the normal `xp-shadow`
endpoint. The protected control completes and returns its reply. The candidate
uses the assignment-bound stateless lane and sends a
valid failed terminal receipt and the serving endpoint returns HTTP 502
with `control turn unavailable`. Both runtimes stay under the 40 USD micros
execution cap. The control shows **400 ms** and **10 USD micros** from one
completed execution. Its breaker reservation is 30 USD micros. The candidate
has zero completed latency and cost measurements. Iteration 2 has zero
recorded outcomes and measurements.

In **Serving outcomes**, select the control's **1** under **Completed**, then
select **Open runtime trace**. The trace page opens in a new tab at the span
for the execution ID shown in the panel. Return to Iteration 1 and select the
candidate's **1** under **Failed**. Use **Open runtime trace** again to open
the candidate's own recorded span.

Run the browser acceptance check with `make verify-experiment-browser` using
Docker, Chromium, and Node.js.

## Enable collection

Apply `xp-control migrate` and upgrade the control plane before enabling
outcome publication. Add a scoped entry to `XP_CREDENTIALS_FILE` with
`serving_latency_write: true`, an actor ID, and a dedicated bearer token. Omit
`write` for this entry. Save the token in a separate protected file and set
`serving_latency_token_file` in the
[protected owner configuration](breakers.md#protected-lane-configuration).
Collection uses the configured registry origin and the owner's
`request_timeout` and `max_in_flight` settings. Set
`serving_latency_schema_version` to `"1.3.0"` to publish runtime outcomes and
available trace IDs. Version `"1.2.0"` publishes runtime outcomes.
Version `"1.1.0"` publishes cost and duration for completed turns. The default
`"1.0.0"` publishes duration for completed turns and works with older control
planes. Older receipts still contribute to completed-turn measurements.
Outcome counts start with 1.2.0 receipts that carry an explicit outcome.

Set `XP_SERVING_TRACE_UI_URL` on `xp-control` to your Jaeger HTTPS base URL.
A path prefix such as `/jaeger` is supported. For the disposable quick start,
`XP_ALLOW_LOOPBACK_HTTP=1` also allows a literal loopback HTTP URL. The
browser opens the configured backend with the trace ID and span ID. Sign in
to the trace backend with its own credentials.

Use the published snapshot and eligibility artifact for the intended iteration.
For more than one protected variant lane in that iteration, use a shared
eligibility allowlist and bind a separate approved subject through each lane's
`breaker.subject_file`. See the [protected serving contract](contracts/breakers.md#protected-serving-lane)
for the file shapes and credential requirements.

### Collect from an assignment-bound stateless lane

On a dedicated stateless deployment whose published pipeline has no JSON
guardrail artifact, supply the existing `scope`, `registry`, `control`,
serving token and receipt writer settings. Configure the `assignment` binding
with the local approved subject, its exact published eligibility bytes, and
one durable assignment store. For example:

```json
{
  "snapshot_file": "/etc/xp/snapshot.json",
  "eligibility_file": "/etc/xp/eligibility.json",
  "subject_file": "/etc/xp/subject.json",
  "assignment_path": "/var/lib/xp/assigned.db",
  "experiment_id": "support-ab",
  "experiment_version": 1,
  "variant_id": "B"
}
```

Store the object under `assignment` and omit `breaker`, `candidate`, and
`session`. Give the serving credential only to the caller approved for that
subject. Start `xp-shadow` normally and send the usual `POST /v1/turns`
request. Omit `subject_file` when the published eligibility is the single
subject object. If the assignment does not match the pinned variant and
pipeline, the request returns HTTP 503 before invoking the runtime.

Publication is best effort. If the receiver is unavailable or the owner's
publication slots are full, serving continues and the owner logs the delivery
failure. The panel reflects the receipts XP retained. Statistical readiness
continues to come from the ledger preview.
