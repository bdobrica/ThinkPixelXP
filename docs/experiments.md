# Experiment overview

Open the [control plane](control-plane.md)'s `/experiments` page with a scoped
read credential. Enter your organization, project, and environment once. Pick
an experiment by name and choose any published iteration. XP labels the current
iteration and shows the exact pipeline version for each arm of the selected
iteration. When an analysis preview is configured, the page shows the planned
allocation, the assignment balance check, and how many assigned subjects were
exposed in each arm. The primary metric panel shows the candidate-minus-control
effect and its confidence interval when available. The evidence status includes
when XP computed the preview and which ledger revision it used. The
[serving telemetry panels](serving-latency.md) show each arm's completed and
failed outcome counts, failure rate, mean runtime duration, and total measured
cost in USD micros. The rate uses retained runtime outcomes. Duration and cost
each show how many completed executions contributed a measurement.
Select an arm's completed or failed count to inspect its retained execution IDs
and open the recorded runtime spans.
**Audit history** shows publication and traffic changes for the selected
iteration, including the authenticated actor and UTC time for each change.
**Guardrail metrics** shows the observed mean and coverage per arm for every
published guardrail pin. **Exposure traces** opens the trace links retained in
validated production exposure evidence from the same ledger revision.

## Quick start

From the repository root, use Bash, Go 1.26+, curl, jq, OpenSSL, and a disposable
PostgreSQL database supplied through `XP_DATABASE_URL`. If port 8080 is in use,
set `XP_LISTEN` to a free loopback address.

```sh
set -euo pipefail
umask 077
dir=$(mktemp -d)
trap 'if [[ -n ${xp_pid:-} ]]; then kill "$xp_pid" 2>/dev/null || true; wait "$xp_pid" || true; fi; rm -rf "$dir"' EXIT
export XP_ORGANIZATION_ID=aa-synthetic XP_PROJECT_ID=seed-7 XP_ENVIRONMENT_ID=qualification
export XP_LISTEN="${XP_LISTEN:-127.0.0.1:8080}" XP_ALLOW_LOOPBACK_HTTP=1
export XP_ARTIFACT_BACKEND=directory XP_ARTIFACT_ROOT="$dir/artifacts"
export XP_CREDENTIALS_FILE="$dir/credentials.json"
export XP_ANALYSIS_PLAN_FILE="$dir/plan.json" XP_ANALYSIS_PROJECTION_FILE="$dir/projection.json"

go run ./tools/xp-aa -diagnostics -next 420 7 400 user binary > "$dir/aa.json"
jq .plan "$dir/aa.json" > "$XP_ANALYSIS_PLAN_FILE"
jq .projection "$dir/aa.json" > "$XP_ANALYSIS_PROJECTION_FILE"
jq .next_projection "$dir/aa.json" > "$dir/projection-next.json"
artifact=$(jq -r '.projection.references[] | select(.kind=="iterations") | .body_base64 | @base64d | fromjson | .eligibility.digest | ltrimstr("sha256:")' "$dir/aa.json")
mkdir -p "$XP_ARTIFACT_ROOT/aa-synthetic/seed-7/qualification"
printf '{}' > "$XP_ARTIFACT_ROOT/aa-synthetic/seed-7/qualification/$artifact"

openssl rand -hex 32 | tr -d '\n' > "$dir/publisher"
openssl rand -hex 32 | tr -d '\n' > "$dir/operator"
openssl rand -hex 32 | tr -d '\n' > "$dir/reader"
jq -n --rawfile publisher "$dir/publisher" --rawfile operator "$dir/operator" \
  --rawfile reader "$dir/reader" --slurpfile plan "$XP_ANALYSIS_PLAN_FILE" '
  [{token:$publisher, actor_id:"publisher", write:true},
   {token:$operator, actor_id:"operator", write:true},
   {token:$reader, actor_id:"reader", write:false}]
  | map(. + {scope:$plan[0].scope})' > "$XP_CREDENTIALS_FILE"
printf 'Authorization: Bearer %s\n' "$(cat "$dir/publisher")" > "$dir/publisher.header"
printf 'Authorization: Bearer %s\n' "$(cat "$dir/operator")" > "$dir/operator.header"

go build -o "$dir/" ./cmd/xp-control ./cmd/xp-statistics
"$dir/xp-control" migrate
"$dir/xp-control" > "$dir/control.log" 2>&1 &
xp_pid=$!
origin="http://$XP_LISTEN"
api="$origin/v1/organizations/aa-synthetic/projects/seed-7/environments/qualification"
curl -fsS --retry 20 --retry-connrefused --retry-delay 1 -X PUT -H "@$dir/publisher.header" "$api"
jq '{schema_version, scope, experiment_id, name:"Synthetic A/A", created_at:.registered_at}' "$XP_ANALYSIS_PLAN_FILE" |
  curl -fsS -H "@$dir/publisher.header" -H 'Content-Type: application/json' --data-binary @- "$api/experiments"
for kind in pipelines metrics iterations; do
  jq -r --arg kind "$kind" '.projection.references[] | select(.kind==$kind) | .body_base64 | @base64d' "$dir/aa.json" |
    while IFS= read -r definition; do
      printf '%s' "$definition" |
        curl -fsS -H "@$dir/publisher.header" -H 'Content-Type: application/json' --data-binary @- "$api/$kind"
    done
done
curl -fsS -X PUT -H "@$dir/operator.header" -H 'Content-Type: application/json' \
  --data-binary '{"schema_version":"1.0.0","experiment_version":1,"state":"running","traffic_basis_points":1000}' \
  "$api/experiments/aa/state"
curl -fsS -X PUT -H "@$dir/operator.header" -H 'Content-Type: application/json' \
  --data-binary '{"schema_version":"1.0.0","experiment_version":1,"state":"paused","traffic_basis_points":0}' \
  "$api/experiments/aa/state"
jq -r '.projection.references[] | select(.kind=="pipelines") | .body_base64 | @base64d | fromjson | .pipeline_version = 2' "$dir/aa.json" |
  curl -fsS -H "@$dir/publisher.header" -H 'Content-Type: application/json' --data-binary @- "$api/pipelines"
jq -r '.projection.references[] | select(.kind=="iterations") | .body_base64 | @base64d | fromjson |
  .experiment_version = 2 | (.variants[] | select(.variant_id=="B") | .pipeline.pipeline_version) = 2' "$dir/aa.json" |
  curl -fsS -H "@$dir/publisher.header" -H 'Content-Type: application/json' --data-binary @- "$api/iterations"
"$dir/xp-statistics" analyze "$XP_ANALYSIS_PLAN_FILE" "$XP_ANALYSIS_PROJECTION_FILE" > "$dir/result.json"
jq '{projection_revision, arms:[.arms[] | {variant_id, assigned, exposed}], health, estimate}' "$dir/result.json"
printf '\nOpen %s/experiments and use the read token in %s/reader\n' "$origin" "$dir"
```

1. Open `/experiments`. Enter `aa-synthetic`, `seed-7`, and `qualification`,
   paste the read token, and select **Load experiments**.
2. Choose **Synthetic A/A (aa)**. **Iteration 2 (current)** shows the candidate
   pinned to `identical v2` and **Analysis preview unavailable**.
3. Choose **Iteration 1**. Both arms show `identical v1`. Compare the assigned
   and exposed counts with the CLI. The planned split is 50% per arm and the
   assignment check reports **No assignment imbalance detected**.
4. Read **Primary metric preview**. The effect and 95% confidence interval
   match the CLI's estimate, rounded for display and expressed in percentage
   points for the binary metric. **Preview computed** shows a UTC timestamp
   alongside **Ledger revision 1**. The result is provisional.
5. In **Audit history**, Iteration 1 shows **Published** by `publisher`,
   then **Resumed** and **Paused** by `operator`, each with a UTC timestamp.
   Switch back to Iteration 2 to see its own **Published** entry.
6. In Iteration 1, check **Guardrail metrics** for `Synthetic guardrail v1`.
   Both arms have observed and unobserved subjects. Open **Exposure traces**
   to see the retained exposure and execution IDs. If `XP_SERVING_TRACE_UI_URL`
   is configured, select **Open exposure trace**. Otherwise the view shows
   the recorded trace and span IDs.

Keep the quick-start shell open while inspecting the page. Use the same page to
switch experiments or iterations. The credential stays in page memory. Reopening
an iteration URL starts with the scope filled in and asks for a read token.

### Refresh the preview

In the same shell, restart `xp-control` with the second retained projection.
The synthetic ledger committed 20 more assignments and outcomes, with 15 more
exposures for the same published iteration.

```sh
kill "$xp_pid"
wait "$xp_pid"
export XP_ANALYSIS_PROJECTION_FILE="$dir/projection-next.json"
"$dir/xp-control" > "$dir/control-next.log" 2>&1 &
xp_pid=$!
curl -fsS --retry 20 --retry-connrefused --retry-delay 1 -H "@$dir/publisher.header" "$api/iterations/aa/1/preview" >/dev/null
"$dir/xp-statistics" analyze "$XP_ANALYSIS_PLAN_FILE" "$XP_ANALYSIS_PROJECTION_FILE" > "$dir/result-next.json"
jq '{projection_revision, arms:[.arms[] | {variant_id, assigned, exposed}], health, estimate}' "$dir/result-next.json"
```

Reload iteration 1 and enter the read token again. The page shows **Ledger
revision 2**, a newer computation time, and 420 assignments with updated
exposure counts. It still explains that evidence is open.

## Configure an analysis preview

Set `XP_ANALYSIS_PLAN_FILE` and `XP_ANALYSIS_PROJECTION_FILE` together in
`xp-control`. Use the same trusted plan and complete ledger export as
[`xp-statistics analyze`](statistics.md#local-preview). The server computes one
preview at startup. Restart with a newer complete ledger export to refresh the
preview for the same plan. The computation time and ledger revision describe
the loaded preview. Evidence status continues to describe completeness.
Iterations without a configured preview still show their published variants
and pins. The preview uses the CLI's evidence-closure rules and shares the
registry's scope authorization. Protect both files as operator-owned inputs.

Run the disposable browser acceptance check with `make verify-experiment-browser`
using Docker, Chromium, and Node.js in addition to the quick start prerequisites.
