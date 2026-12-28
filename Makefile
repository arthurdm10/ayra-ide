SHELL := bash
GO   ?= go
CONTAINER ?= podman
TAGS := novulkan
BIN  := ayra-ide
PKG  := ./cmd/ayra-ide

PERF_RUN    ?= Allocs
BENCH_COUNT ?= 10
WINDOW_FRAMES ?= 200x
WINDOW_COUNT  ?= 6

.PHONY: build run test test-fast test-race vet lint perf bench bench-compare bench-window ci gdb-matrix rr-test check-links clean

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
	$(GO) vet -tags "$(TAGS) windowbench" ./...

lint:
	golangci-lint run

# perf runs the allocation tests without the race detector, under which they
# cannot measure. It fails if the frame gate did not run, so renaming that test
# or changing PERF_RUN cannot switch it off.
perf:
	@mkdir -p build
	set -o pipefail; $(GO) test -tags $(TAGS) -count=1 -v -run '$(PERF_RUN)' ./internal/... 2>&1 | tee build/perf-test.log
	@if grep -qE -- '--- SKIP|not measured' build/perf-test.log; then echo "make perf: a test did not measure (see above)"; exit 1; fi
	@if ! grep -qE -- '^--- PASS: TestShellFrameAllocs ' build/perf-test.log; then echo "make perf: TestShellFrameAllocs did not run"; exit 1; fi

# bench times a frame of each scenario; compare two saved files with benchstat.
bench:
	@mkdir -p build/bench
	set -o pipefail; $(GO) test -tags $(TAGS) -run '^$$' -bench . -benchmem -count $(BENCH_COUNT) ./internal/ui/panels | tee build/bench/$$(git rev-parse --short HEAD).txt

# bench-compare fails if a frame got slower than on the merge base with BASE. It
# is not part of ci: it takes minutes, and a loaded machine hides slowdowns.
bench-compare:
	GO="$(GO)" TAGS="$(TAGS)" BASE="$(BASE)" BENCH_COUNT="$(BENCH_COUNT)" BENCH_THRESHOLD="$(BENCH_THRESHOLD)" bash scripts/bench-compare.sh

# bench-window times the drawing step of each scenario in a real window. It
# needs a desktop session; compare only runs at the same window size.
bench-window:
	@mkdir -p build/bench
	set -o pipefail; $(GO) test -tags "$(TAGS) windowbench" -run '^$$' -bench '^BenchmarkWindowFrame$$' -benchtime $(WINDOW_FRAMES) -count $(WINDOW_COUNT) ./internal/ui/panels | tee build/bench/window-$$(git rev-parse --short HEAD).txt

# ci is the full gate: any skipped test fails it, so a missing tool cannot
# silently pass.
ci: build vet lint perf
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

# rr-test runs the rr-tagged replay tests in a container per pair of rr and GDB.
rr-test:
	CONTAINER=$(CONTAINER) bash scripts/rr-test.sh

# check-links verifies every embedded lesson source and archive URL over HTTP.
check-links:
	$(GO) test -tags "$(TAGS) links" -run TestLessonLinks -count=1 ./internal/tutorial

clean:
	rm -f $(BIN)
