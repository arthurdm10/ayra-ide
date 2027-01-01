#!/usr/bin/env bash
# Runs the `qemu` build-tag tests (programs on an emulated machine) against the
# oldest to the newest QEMU and GDB that current distributions ship, one
# container per pair, all at the same time. Exits non-zero if any row failed,
# skipped a test, or got another QEMU or GDB than its row names (image drift).
#
# Usage: bash scripts/qemu-test.sh
# CONTAINER selects the runtime (default: podman, else docker).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

CONTAINER=${CONTAINER:-$(command -v podman || command -v docker || true)}
if [[ -z $CONTAINER ]]; then
	echo "qemu-test: no container runtime (install podman or docker)" >&2
	exit 1
fi

APT='apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends gdb binutils nasm clang qemu-system-x86 >/dev/null'
DNF='dnf install -y -q --setopt=install_weak_deps=False gdb binutils nasm clang qemu-system-x86-core >/dev/null'

# QEMU|GDB major|image|install command
ROWS=(
	"6.2|12|docker.io/library/ubuntu:22.04|$APT"
	"8.2|15|docker.io/library/ubuntu:24.04|$APT"
	"10.0|16|docker.io/library/debian:trixie|$APT"
	"11.1|18|registry.fedoraproject.org/fedora:45|$DNF"
)

mkdir -p build/qemu-test
CGO_ENABLED=0 go test -c -tags 'novulkan qemu' -o build/qemu-test/debug.test ./internal/debug
CGO_ENABLED=0 go test -c -tags 'novulkan qemu' -o build/qemu-test/app.test ./internal/app

run_row() {
	local qemu gdb image install rc=0 result gotqemu gotgdb log
	IFS='|' read -r qemu gdb image install <<<"$1"
	log="build/qemu-test/qemu-$qemu-gdb-$gdb.log"
	"$CONTAINER" run --rm -v "$PWD/build/qemu-test:/w:ro" -v "$PWD/docs:/docs:ro" "$image" sh -c "{ $install; } || exit 1"'
		qemu-system-x86_64 --version
		gdb --version | head -1
		rc=0
		for pkg in debug app; do
			/w/$pkg.test -test.v -test.count=1 -test.timeout 5m -test.run QEMU >/tmp/$pkg.log 2>&1 || rc=1
			cat /tmp/$pkg.log
			grep -q "^--- PASS: TestQEMU" /tmp/$pkg.log || { echo "qemu-test: no QEMU test passed in $pkg"; rc=1; }
		done
		exit $rc
	' >"$log" 2>&1 || rc=$?

	gotqemu=$(sed -n 's/^QEMU emulator version \([0-9]*\.[0-9]*\).*/\1/p' "$log" | head -1)
	# The first dotted number on the banner, as in "GNU gdb (Debian 16.3-1) 16.3".
	gotgdb=$(grep -m1 '^GNU gdb' "$log" | grep -oE '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -1 || true)
	if ((rc)) && [[ -z $gotqemu || -z $gotgdb ]]; then
		result="FAIL (setup, exit $rc)"
	elif [[ $gotqemu != "$qemu" || ${gotgdb%%.*} != "$gdb" ]]; then
		result="FAIL (image drift)"
	elif grep -q -- '--- SKIP' "$log"; then
		result="FAIL (skipped tests)"
	elif ((rc)); then
		result="FAIL (exit $rc)"
	else
		result=PASS
	fi
	if [[ $result != PASS ]]; then
		echo "== $log" >&2
		grep -E -- '^ *--- (FAIL|SKIP)|^(E:|Error|qemu-test:|panic:)' "$log" >&2 || tail -n 20 "$log" >&2
	fi
	echo "${gotqemu:-?} | ${gotgdb:-?} | $image | $result"
	[[ $result == PASS ]]
}

pids=()
for i in "${!ROWS[@]}"; do
	run_row "${ROWS[i]}" >"build/qemu-test/row-$i.txt" &
	pids+=($!)
done
failed=0
for pid in "${pids[@]}"; do
	wait "$pid" || failed=1
done

echo "qemu | gdb | image | result"
for i in "${!ROWS[@]}"; do cat "build/qemu-test/row-$i.txt"; done
exit "$failed"
