# Inspect a shadow turn

Use a dedicated route for stateless, approved inputs. Configure two published
pipeline versions and a separate candidate runtime with its own credential.
The candidate credential needs access only to an isolated execution profile
that denies business writes. Start with synthetic input.

## Quick start

Build the serving adapter and start it with your deployment configuration.
The [configuration reference](#configuration) lists the required settings.

```sh
go build -o xp-shadow ./cmd/xp-shadow
XP_SHADOW_CONFIG=/etc/thinkpixel/shadow.json ./xp-shadow
```

Set `SHADOW_URL` to the adapter's origin, and set `SERVE_TOKEN_FILE` and
`INSPECT_TOKEN_FILE` to the paths of its two caller credentials. Send one turn
through the normal serving endpoint. The workflow below uses `curl` and `jq`.

<!-- shadow-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"What is the status of the sample ticket?"}'
jq -r .reply turn.json
```

The reply comes from the control. The comparison ID is present when the
adapter has capacity to schedule the candidate. A candidate may still be
running when the reply arrives.

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry 30 --retry-delay 1 --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq '{control, candidate}' comparison.json
```
<!-- /shadow-acceptance -->

With trace export enabled on the adapter and both runtimes, look up each
arm's `trace.trace_id` and `trace.span_id` in your trace backend.
The shadow span carries `execution.purpose=shadow`. Its saved result reports
`outcome`, `cost` (USD micros), and `duration_ms` measured by the runtime.
`unconfirmed` means the adapter did not receive a valid terminal receipt and
has no confirmed usage. A missing trace means the runtime supplied no valid
correlation for that turn. Use these results to inspect candidate behavior
before exposure.

## Configuration

Supply a protected JSON file through `XP_SHADOW_CONFIG`.

| Field | Value |
| --- | --- |
| `scope` | XP `organization_id`, `project_id`, and `environment_id`. |
| `serve_token_file`, `inspect_token_file` | Distinct credentials for approved serving traffic and operator reads. Restrict the serving credential to callers authorized to copy the input to the candidate. |
| `registry` | Scoped XP registry origin `url` and read credential `token_file`. Both versions are resolved on startup. |
| `control`, `candidate` | Each has an origin `url`, a `token_file`, a `pipeline` with `pipeline_id` and `pipeline_version`, and a positive `max_cost_micros` ceiling. Omit `candidate` to serve control only. Candidate origin, credentials and pipeline version must be distinct from the control. |
| `journal_path` | Private bbolt file for retained results, required with a candidate. |
| `listen`, `tls_cert_file`, `tls_key_file` | HTTPS listener, default `127.0.0.1:8083`. Set `allow_loopback_http` for explicitly allowed plaintext literal loopback listeners and upstream origins. |
| `request_timeout`, `candidate_timeout`, `max_in_flight` | Control and registry timeout (default `30s`), candidate timeout (`30s`), and maximum concurrent candidate tasks (`1`). |
| `otlp_traces_url` | Optional trusted OTLP/HTTP traces endpoint. Runtimes also need export to your trace backend. |

Connect services that implement the
[versioned turn contract](contracts/shadow.md). Configure candidate runtime
admission, tool and network policy, and isolated state before enabling the
candidate. The current integration targets bounded, stateless JSON turns.
