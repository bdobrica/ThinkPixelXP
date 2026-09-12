PYTHON ?= python3
GO ?= go

.PHONY: verify verify-postgres vectors
verify:
	$(PYTHON) scripts/generate_assignment_vectors.py --check
	$(PYTHON) -m unittest discover -s tests -v
	$(GO) test -race ./...
	$(GO) vet ./...
	test -z "$$(gofmt -l sdk/go tests/assignmentdriver contracts controlplane cmd)"

verify-postgres:
	bash scripts/test_postgres.sh

vectors:
	$(PYTHON) scripts/generate_assignment_vectors.py
