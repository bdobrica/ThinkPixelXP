PYTHON ?= python3
GO ?= go
CHROMIUM ?= chromium

.PHONY: verify verify-postgres verify-offline verify-offline-browser verify-nats verify-ledger verify-otel verify-clickhouse verify-statistics verify-storage verify-storage-external verify-shadow-browser verify-experiment-browser vectors
verify:
	$(PYTHON) scripts/generate_assignment_vectors.py --check
	$(PYTHON) -m unittest discover -s tests -v
	$(GO) test -race ./...
	$(GO) vet ./...
	test -z "$$(gofmt -l sdk/go tests/assignmentdriver contracts controlplane backbone ledger analytics statistics breakers objectstore datasets offline shadow cmd tools)"

verify-storage:
	bash scripts/test_storage.sh

verify-storage-external:
	XP_TEST_S3=1 $(GO) test -race -count=1 -run TestCompatibility -v ./objectstore/s3

verify-statistics:
	$(PYTHON) scripts/generate_statistics_vectors.py --check
	XP_STATISTICS_QUALIFY=1 $(GO) test -race -count=1 -v ./statistics

verify-postgres:
	bash scripts/test_postgres.sh

verify-offline:
	bash scripts/test_storage.sh bash scripts/test_postgres.sh ./offline/integration

verify-offline-browser:
	XP_OFFLINE_BROWSER="$(CHROMIUM)" bash scripts/test_postgres.sh ./offline/integration -run '^TestOfflineComparison$$/^(trial_cost_quick_start|tool-enabled_quick_start)$$'

verify-shadow-browser:
	XP_SHADOW_BROWSER="$(CHROMIUM)" $(GO) test -race -count=1 -run '^TestDiagnosticsShadowQuickStart$$' -v ./shadow/integration

verify-experiment-browser:
	XP_EXPERIMENT_BROWSER="$(CHROMIUM)" bash scripts/test_postgres.sh ./controlplane/integration

verify-nats:
	bash scripts/test_nats.sh

verify-ledger:
	bash scripts/test_ledger.sh

verify-otel:
	bash scripts/test_otel.sh

verify-clickhouse:
	bash scripts/test_clickhouse.sh

vectors:
	$(PYTHON) scripts/generate_assignment_vectors.py
