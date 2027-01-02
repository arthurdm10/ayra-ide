SHELL := bash
GO   ?= go
CONTAINER ?= podman
TAGS := novulkan
BIN  := ayra-ide
PKG  := ./cmd/ayra-ide
APP_ID := ayra-ide
LDFLAGS := -X 'gioui.org/app.ID=$(APP_ID)'
PREFIX ?= $(HOME)/.local
DESTDIR ?=
ICON_SIZES := 32 48 64 128 256 512

GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0

PERF_RUN    ?= Allocs
BENCH_COUNT ?= 10
WINDOW_FRAMES ?= 200x
WINDOW_COUNT  ?= 6

.PHONY: build run install uninstall test test-fast test-race vet lint perf bench bench-compare bench-window ci ci-static ci-test gdb-matrix rr-test qemu-test qemu-race check-links tidy-check vuln clean

build:
	$(GO) build -tags $(TAGS) -ldflags "$(LDFLAGS)" -o $(BIN) $(PKG)

install: build
	install -Dm755 $(BIN) "$(DESTDIR)$(PREFIX)/bin/$(BIN)"
	for s in $(ICON_SIZES); do \
		install -Dm644 "assets/icons/hicolor/$${s}x$${s}/apps/ayra-ide.png" "$(DESTDIR)$(PREFIX)/share/icons/hicolor/$${s}x$${s}/apps/ayra-ide.png"; \
	done
	install -Dm644 assets/ayra-ide.desktop "$(DESTDIR)$(PREFIX)/share/applications/ayra-ide.desktop"
	@if [ -z "$(DESTDIR)" ]; then \
		command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$(PREFIX)/share/applications" || true; \
		command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f "$(PREFIX)/share/icons/hicolor" || true; \
	fi

uninstall:
	rm -f "$(DESTDIR)$(PREFIX)/bin/$(BIN)"
	rm -f "$(DESTDIR)$(PREFIX)/share/applications/ayra-ide.desktop"
	for s in $(ICON_SIZES); do \
		rm -f "$(DESTDIR)$(PREFIX)/share/icons/hicolor/$${s}x$${s}/apps/ayra-ide.png"; \
	done
	@if [ -z "$(DESTDIR)" ]; then \
		command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$(PREFIX)/share/applications" || true; \
		command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f "$(PREFIX)/share/icons/hicolor" || true; \
	fi

run: build
	./$(BIN)

test:
	$(GO) test -tags $(TAGS) -v ./...

# test-fast runs the same tests in parallel shards; RACE=1 adds the race
# detector, PART=k/n runs the k-th of n parts.
test-fast:
	GO="$(GO)" TAGS="$(TAGS)" RACE="$(RACE)" NO_SKIP="$(NO_SKIP)" PART="$(PART)" bash scripts/test-fast.sh

test-race:
	$(GO) test -race -tags $(TAGS) ./...

vet:
	$(GO) vet -tags "$(TAGS) windowbench qemu" ./...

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
# silently pass. The CI workflow runs it on separate machines: once without
# ci-test (make --assume-old=ci-test ci), and ci-test in parts (PART=k/n). So
# what is added to ci runs there too, and the tests stay in ci-test.
ci: ci-static ci-test

# Under make -j the tests wait for ci-static: each of the two uses every core.
.NOTPARALLEL: ci

ci-test:
	$(MAKE) test-fast RACE=1 NO_SKIP=1

ci-static: tidy-check build vet lint perf
	./$(BIN) --doctor
	@out=$$(env -u DISPLAY -u WAYLAND_DISPLAY ./$(BIN) --grade --format text \
		--tests internal/headless/testdata/grade/tests internal/headless/testdata/grade/programs); \
	code=$$?; echo "$$out"; \
	if [ $$code -ne 1 ] || ! echo "$$out" | grep -q '^1/3 programs passed$$'; then \
		echo "make ci: headless grading without a display failed (exit $$code)"; exit 1; fi

# tidy-check fails if go.mod or go.sum is not what `go mod tidy` writes.
tidy-check:
	$(GO) mod tidy -diff

# vuln fails if the code calls a function with a known vulnerability. It is not
# part of ci: a new advisory would fail changes that have nothing to do with it.
vuln:
	$(GO) run $(GOVULNCHECK) -tags $(TAGS) ./...

# gdb-matrix runs the GDB integration and headless tests in containers for GDB 12-18.
gdb-matrix:
	CONTAINER=$(CONTAINER) bash scripts/gdb-matrix.sh

# qemu-test runs the qemu-tagged machine tests in a container per pair of QEMU and GDB.
qemu-test:
	CONTAINER=$(CONTAINER) bash scripts/qemu-test.sh

# qemu-race runs the same tests here, with the local QEMU and the race detector.
qemu-race:
	$(GO) test -race -count=1 -tags "$(TAGS) qemu" -run QEMU ./internal/debug ./internal/app

# rr-test runs the rr-tagged replay tests in a container per pair of rr and GDB.
rr-test:
	CONTAINER=$(CONTAINER) bash scripts/rr-test.sh

# check-links verifies every embedded lesson source and archive URL over HTTP.
check-links:
	$(GO) test -tags "$(TAGS) links" -run TestLessonLinks -count=1 ./internal/tutorial

clean:
	rm -f $(BIN)
