# Running the XP event backbone

Requires Go 1.26.0, Docker Compose for local NATS, and durable application-owned
storage. See the [transport contract](contracts/event-backbone.md) for authority,
delivery, limits and reference-validation boundaries.

To add reference validation and provisional analysis-unit projections to the same
consumer process, follow the optional [ledger setup](ledger.md). Raw-only consumers
and their existing inbox files remain compatible.

## Local NATS

```sh
docker compose up -d nats
export XP_NATS_URL=nats://127.0.0.1:4222
export XP_ALLOW_LOOPBACK_NATS=1
export XP_ORGANIZATION_ID=org-demo
export XP_PROJECT_ID=project-demo
export XP_ENVIRONMENT_ID=test
go run ./cmd/xp-events provision
```

The development server pins NATS 2.14.6, enables file-backed JetStream with
`sync_interval: always`, and retains a named Docker volume across ordinary
`docker compose down` / `up`. Do not remove that volume unless deliberately
discarding its evidence. Port 4222 binds only host loopback; there is no exposed
monitoring/admin HTTP port. It is unauthenticated development infrastructure:
trusted host processes and containers on its Compose network can access it.
Do not use that configuration for production or sensitive data.

`provision` explicitly creates the scoped stream and durable `xp_ingest_v1`
consumer. It is idempotent for the same config and does not silently alter an
existing stream. `XP_STREAM_MAX_BYTES` can set its initial byte capacity;
`XP_NATS_CONSUMER` selects a separate durable name for independent replay.

## Authenticated ingestion and raw consumer

Supply an external `XP_CREDENTIALS_FILE` JSON array using the control service's
credential shape: each entry has `token`, `actor_id`, `scope`, and `write: true`.
Generate high-entropy tokens of at least 32 characters outside this repository;
scope must equal the configured environment. `actor_id` must equal the submitted
event's `producer_id`. Do not place credential files in agent state or source.

In one terminal, with the scope/NATS environment above:

```sh
# Set XP_CREDENTIALS_FILE to your externally provisioned credential file.
export XP_EVENT_STORE=/tmp/xp-demo-outbox.db
export XP_ALLOW_LOOPBACK_HTTP=1
go run ./cmd/xp-events serve
```

In another terminal with the same scope/NATS environment:

```sh
export XP_EVENT_STORE=/tmp/xp-demo-inbox.db
go run ./cmd/xp-events consume
```

The demo `/tmp` paths are only for synthetic development data. Use persistent,
private volumes for real evidence. Never use the same file for the outbox and
inbox, share a file between processes, or discard a full file to resume ingestion.

POST one unchanged EventEnvelope to `http://127.0.0.1:8081/v1/events` with bearer
authorization and JSON content type. The synthetic examples in
`contracts/v1/examples/` cover all five event kinds. The submitted producer must
match the credential identity. `202` confirms **local custody**, not analysis
approval; while NATS is unavailable the process keeps accepting up to its local
bounds. Observe reported delivery errors and store usage, not HTTP success alone.

The Go `backbone.Store` implements a local outbox and a raw inbox; `Publisher` and
`Inbox` are replaceable ports. Applications may enqueue locally and run
`RunPublisher` in the background. NATS integration is in `backbone/natsjs`.
`Stats`, `Get`, and paginated `Scan` expose storage health and raw evidence through
the owning process; no unauthenticated payload inspection endpoint is added.

Submit retained SDK assignments with a stable event ID allocated once and the
original `assigned_at` as `occurred_at`. Reuse that same envelope on retries.
Decide itself still performs no network operation. The existing assignment store
and new outbox are separate transactions: applications must retain failed
submissions/reconcile retained assignments or supply an atomic combined adapter
before claiming end-to-end assignment-to-event delivery. No automatic SDK emitter
or cross-component database access is introduced by this task.

## Production configuration and permissions

Use `tls://` for `XP_NATS_URL`, externally provisioned NATS user credentials via
`XP_NATS_CREDENTIALS_FILE` or certificate authentication via
`XP_NATS_CERT_FILE`/`XP_NATS_KEY_FILE`, and `XP_NATS_CA_FILE` when needed. URL-embedded
credentials, arbitrary plaintext hosts and discovered server URLs are rejected.
The connection verifies TLS with the configured roots; there is no insecure-skip
option. Configure the server's authentication/authorization separately.

For HTTPS ingestion set `XP_TLS_CERT_FILE` and `XP_TLS_KEY_FILE`, and optionally
`XP_EVENT_LISTEN` (default `127.0.0.1:8081`). The plaintext HTTP escape hatch only
accepts a literal loopback bind IP. Keep all development flags off in production.

The provisioner uses three replicas outside explicit development mode. Deploy a
three-node JetStream cluster on persistent storage, enable synchronous writes,
test backups/restores and failure handling, and provision per-scope capacity before
use. A single local server is not a high-availability or machine-loss guarantee.

Separate provisioner, ingress-publisher and consumer NATS credentials. Let
`S = backbone.StreamName(scope)` and `P = backbone.Prefix(scope)`:

| Principal | Publish/request permissions | Subscribe permissions |
| --- | --- | --- |
| Ingress publisher | Exactly the five `P.<event_type>` subjects | Its private reply inbox |
| Raw consumer | `$JS.API.CONSUMER.INFO.S.<durable>`, `$JS.API.CONSUMER.MSG.NEXT.S.<durable>`, scoped `$JS.ACK.S.<durable>.>` | Its private reply inbox |
| Provisioner | Scoped stream/consumer management requests for S | Its private reply inbox |

These are subject templates, not literal configuration values. Use the exact
encoded names, account boundaries and client inbox prefixes from your deployment.
The NATS account MUST deny untrusted direct publishing and cross-scope management,
pull and ACK requests; do not grant runtime clients `$JS.>` or `xp.>` permissions.
Only administrative tooling may create/update/delete streams/consumers. Consumer
binding uses INFO; it does not auto-provision on startup. Provision before starting
the consumer. The producer can recover from an initially unavailable broker.

One consuming inbox owner commits identity state for a scope. To scale processing,
implement the atomic Inbox port with shared transactions rather than acknowledging
external side effects before recording deduplication. Keep ClickHouse projections
and runtime authorization separate from raw evidence authority.

## Verification

```sh
make verify PYTHON=.venv/bin/python
make verify-nats
```

The integration target creates and removes only its own disposable, loopback-only
NATS container using synthetic events; it never uses the development volume.
No TLS/authenticated production cluster, machine-loss recovery, archival path or
analytical materialization is claimed by these tests.

NATS reference behavior: [stream retention](https://docs.nats.io/nats-concepts/jetstream/streams),
[consumer acknowledgement](https://docs.nats.io/nats-concepts/jetstream/consumers),
and the [official Go JetStream API](https://github.com/nats-io/nats.go/blob/v1.53.1/jetstream/README.md).
