PYTHON ?= python3
GO ?= go

.PHONY: verify verify-postgres verify-nats verify-ledger verify-otel vectors
verify:
	$(PYTHON) scripts/generate_assignment_vectors.py --check
	$(PYTHON) -m unittest discover -s tests -v
	$(GO) test -race ./...
	$(GO) vet ./...
	test -z "$$(gofmt -l sdk/go tests/assignmentdriver contracts controlplane backbone ledger cmd)"

verify-postgres:
	bash scripts/test_postgres.sh

verify-nats:
	bash scripts/test_nats.sh

verify-ledger:
	bash scripts/test_ledger.sh

verify-otel:
	bash scripts/test_otel.sh

vectors:
	$(PYTHON) scripts/generate_assignment_vectors.py
