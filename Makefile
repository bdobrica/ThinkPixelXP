PYTHON ?= python3
GO ?= go

.PHONY: verify verify-postgres verify-nats vectors
verify:
	$(PYTHON) scripts/generate_assignment_vectors.py --check
	$(PYTHON) -m unittest discover -s tests -v
	$(GO) test -race ./...
	$(GO) vet ./...
	test -z "$$(gofmt -l sdk/go tests/assignmentdriver contracts controlplane backbone cmd)"

verify-postgres:
	bash scripts/test_postgres.sh

verify-nats:
	bash scripts/test_nats.sh

vectors:
	$(PYTHON) scripts/generate_assignment_vectors.py
