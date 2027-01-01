# Experiment overview

Open the [control plane](control-plane.md)'s `/experiments` page with a scoped
read credential. Enter the organization, project, environment, experiment ID,
and published iteration number. XP shows the immutable pipeline version for each
variant. When an analysis preview is configured, it also shows the numbers of
assigned subjects and subjects with a recorded exposure in the analysis population.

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

go run ./tools/xp-aa 7 400 user binary > "$dir/aa.json"
jq .plan "$dir/aa.json" > "$XP_ANALYSIS_PLAN_FILE"
jq .projection "$dir/aa.json" > "$XP_ANALYSIS_PROJECTION_FILE"
artifact=$(jq -r '.projection.references[] | select(.kind=="iterations") | .body_base64 | @base64d | fromjson | .eligibility.digest | ltrimstr("sha256:")' "$dir/aa.json")
mkdir -p "$XP_ARTIFACT_ROOT/aa-synthetic/seed-7/qualification"
printf '{}' > "$XP_ARTIFACT_ROOT/aa-synthetic/seed-7/qualification/$artifact"

openssl rand -hex 32 | tr -d '\n' > "$dir/publisher"
openssl rand -hex 32 | tr -d '\n' > "$dir/reader"
jq -n --rawfile publisher "$dir/publisher" --rawfile reader "$dir/reader" --slurpfile plan "$XP_ANALYSIS_PLAN_FILE" '
  [{token:$publisher, actor_id:"publisher", write:true}, {token:$reader, actor_id:"reader", write:false}]
  | map(. + {scope:$plan[0].scope})' > "$XP_CREDENTIALS_FILE"
printf 'Authorization: Bearer %s\n' "$(cat "$dir/publisher")" > "$dir/publisher.header"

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
    curl -fsS -H "@$dir/publisher.header" -H 'Content-Type: application/json' --data-binary @- "$api/$kind"
done
"$dir/xp-statistics" analyze "$XP_ANALYSIS_PLAN_FILE" "$XP_ANALYSIS_PROJECTION_FILE" > "$dir/result.json"
jq '{arms:[.arms[] | {variant_id, assigned, exposed}], health:(.health | {state, reasons})}' "$dir/result.json"
printf '\nOpen %s/experiments and use the read token in %s/reader\n' "$origin" "$dir"
```

Open `/experiments`. Enter `aa-synthetic`, `seed-7`, `qualification`,
experiment `aa`, and iteration `1`. Paste the read token and select **Open
iteration**. Both arms should show pipeline `identical` version `1`. The two
assigned counts add up to 400 and match the CLI per arm. The fixture has no
exposure events, so each arm shows zero exposed subjects. The page reports
**Result not ready** and explains that evidence is still open.

## Configure an analysis preview

Set `XP_ANALYSIS_PLAN_FILE` and `XP_ANALYSIS_PROJECTION_FILE` together in
`xp-control`. Use the same trusted plan and complete ledger export as
[`xp-statistics analyze`](statistics.md#local-preview). The server computes one
preview at startup. Restart with a fresh pair of files to refresh it. Iterations
without a configured preview still show their published variants and pins. The
preview uses the CLI's evidence-closure rules and shares the registry's scope
authorization. Protect both files as operator-owned inputs.

Run the disposable browser acceptance check with `make verify-experiment-browser`
using Docker, Chromium, and Node.js in addition to the quick start prerequisites.
