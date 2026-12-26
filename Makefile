SHELL := bash
GO   ?= go
CONTAINER ?= podman
TAGS := novulkan
BIN  := ayra-ide
PKG  := ./cmd/ayra-ide

.PHONY: build run test test-fast test-race vet lint ci gdb-matrix rr-test check-links clean

build:
	$(GO) build -tags $(TAGS) -o $(BIN) $(PKG)

run: build
	./$(BIN)

test:
	$(GO) test -tags $(TAGS) -v ./...

# test-fast runs the same tests in parallel shards; RACE=1 adds the race detector.
test-fast:
	GO="$(GO)" TAGS="$(TAGS)" RACE="$(RACE)" bash scripts/test-fast.sh

test-race:
	$(GO) test -race -tags $(TAGS) ./...

vet:
	$(GO) vet -tags $(TAGS) ./...

lint:
	golangci-lint run

# ci is the full gate: any skipped test fails it, so a missing tool cannot
# silently pass.
ci: build vet lint
	./$(BIN) --doctor
	set -o pipefail; $(GO) test -race -count=1 -tags $(TAGS) -v ./... 2>&1 | tee .ci-test.log
	@if grep -E -- '--- SKIP' .ci-test.log; then echo "make ci: skipped tests count as failures (see above)"; exit 1; fi
	@out=$$(env -u DISPLAY -u WAYLAND_DISPLAY ./$(BIN) --grade --format text \
		--tests internal/headless/testdata/grade/tests internal/headless/testdata/grade/programs); \
	code=$$?; echo "$$out"; \
	if [ $$code -ne 1 ] || ! echo "$$out" | grep -q '^1/3 programs passed$$'; then \
		echo "make ci: headless grading without a display failed (exit $$code)"; exit 1; fi

# gdb-matrix runs the GDB integration and headless tests in containers for GDB 12-18.
gdb-matrix:
	CONTAINER=$(CONTAINER) bash scripts/gdb-matrix.sh

# rr-test runs the rr-tagged replay tests in a container with rr and GDB.
rr-test:
	CONTAINER=$(CONTAINER) bash scripts/rr-test.sh

# check-links verifies every embedded lesson source and archive URL over HTTP.
check-links:
	$(GO) test -tags "$(TAGS) links" -run TestLessonLinks -count=1 ./internal/tutorial

clean:
	rm -f $(BIN)
