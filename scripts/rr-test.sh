#!/usr/bin/env bash
# Runs the `rr` build-tag tests (rr record and replay) in a container that has rr
# and GDB. Same shape as scripts/gdb-matrix.sh.
#
# Usage: scripts/rr-test.sh
# CONTAINER selects the runtime (default: podman, else docker).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

CONTAINER=${CONTAINER:-$(command -v podman || command -v docker || true)}
if [[ -z $CONTAINER ]]; then
	echo "rr-test: no container runtime (install podman or docker)" >&2
	exit 1
fi

mkdir -p build
log=build/rr-test.log

# Vet and the two builds are independent: run them together, each with its own
# log. `make vet` and `make lint` do not see files behind the rr tag.
go vet -tags 'novulkan rr' ./internal/debug ./internal/app >build/rr-vet.log 2>&1 &
vet=$!
CGO_ENABLED=0 go test -c -tags 'novulkan rr' -o build/debug-rr.test ./internal/debug >build/rr-build-debug.log 2>&1 &
debug=$!
CGO_ENABLED=0 go test -c -tags 'novulkan rr' -o build/app-rr.test ./internal/app >build/rr-build-app.log 2>&1 &
app=$!
failed=0
for job in "$vet vet" "$debug build-debug" "$app build-app"; do
	if ! wait "${job% *}"; then
		echo "rr-test: ${job#* } failed:" >&2
		cat "build/rr-${job#* }.log" >&2
		failed=1
	fi
done
((failed == 0)) || exit 1

rc=0
"$CONTAINER" run --rm --cap-add=SYS_PTRACE --security-opt seccomp=unconfined \
	-v "$PWD/build:/w:ro" docker.io/library/debian:trixie sh -c '
	apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends gdb binutils nasm gcc libc6-dev rr >/dev/null || exit 1
	rr --version
	/w/debug-rr.test -test.v -test.count=1 -test.run RR >/tmp/debug.log 2>&1 & d=$!
	/w/app-rr.test -test.v -test.count=1 -test.run RR >/tmp/app.log 2>&1 & a=$!
	rc=0
	wait $d || rc=1
	wait $a || rc=1
	echo "=== internal/debug"; cat /tmp/debug.log
	echo "=== internal/app"; cat /tmp/app.log
	# -run RR also selects ordinary tests with RR in their name; require real ones.
	for pkg in debug app; do
		grep -q "^--- PASS: TestRR" /tmp/$pkg.log || { echo "rr-test: no RR test passed in internal/$pkg"; rc=1; }
	done
	exit $rc
' >"$log" 2>&1 || rc=$?
cat "$log"
if grep -q -- '--- SKIP' "$log"; then
	echo "rr-test: FAIL (skipped tests, $log)" >&2
	exit 1
fi
if ((rc)); then
	echo "rr-test: FAIL (exit $rc, $log)" >&2
	exit 1
fi
echo "rr-test: PASS"
