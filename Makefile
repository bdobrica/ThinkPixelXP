PYTHON ?= python3
GO ?= go

.PHONY: verify vectors
verify:
	$(PYTHON) scripts/generate_assignment_vectors.py --check
	$(PYTHON) -m unittest discover -s tests -v
	$(GO) test -race ./sdk/go/assignment
	$(GO) vet ./...
	test -z "$$(gofmt -l sdk/go tests/assignmentdriver)"

vectors:
	$(PYTHON) scripts/generate_assignment_vectors.py
