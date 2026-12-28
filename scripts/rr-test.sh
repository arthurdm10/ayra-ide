#!/usr/bin/env bash
# Runs the `rr` build-tag tests (rr record and replay) against the pairs of rr
# and GDB that distributions ship, one container per pair. Every row runs even if
# an earlier one fails. Exits non-zero if any row failed, skipped a test, or got
# another rr or GDB than its row names (image drift).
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

APT='apt-get update -qq >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends gdb binutils nasm gcc libc6-dev rr >/dev/null'
DNF='dnf install -y -q --setopt=install_weak_deps=False gdb binutils nasm gcc glibc-devel rr >/dev/null'
# At kernel.perf_event_paranoid 2, the usual setting, rr 5.7 records only without
# its syscall buffer (-n). The wrapper does not exec rr: a test finds the trace
# by its place in the arguments, which the shell keeps as the engine passed them.
APT_NOBUF="$APT"' && printf "%s\n" "#!/bin/sh" "if [ \"\$1\" = record ]; then shift; /usr/bin/rr record -n \"\$@\"; else exec /usr/bin/rr \"\$@\"; fi" >/usr/local/bin/rr && chmod +x /usr/local/bin/rr'

# rr|GDB major|image|install command. Alpine and Arch do not package rr. The rr
# of Ubuntu 22.04 (5.5.0) and Debian bookworm (5.6.0) does not know AMD Zen 4.
ROWS=(
	"5.7.0|15|docker.io/library/ubuntu:24.04|$APT_NOBUF"
	"5.9.0|16|docker.io/library/debian:trixie|$APT"
	"5.9.0|17|registry.fedoraproject.org/fedora:42|$DNF"
	"5.10.0|18|registry.fedoraproject.org/fedora:43|$DNF"
)

mkdir -p build/rr-test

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

summary=()
for row in "${ROWS[@]}"; do
	IFS='|' read -r rr gdb image install <<<"$row"
	log="build/rr-test/rr-$rr-gdb-$gdb.log"
	echo "== rr $rr with GDB $gdb on $image (log: $log)"
	rc=0
	"$CONTAINER" run --rm --cap-add=SYS_PTRACE --security-opt seccomp=unconfined \
		-v "$PWD/build:/w:ro" "$image" sh -c "{ $install; } || exit 1"'
		rr --version
		gdb --version | head -1
		# Without this, every test waits for a recording that cannot start.
		rr record -o /tmp/probe /bin/true || { echo "rr-test: rr cannot record on this host"; exit 1; }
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

	gotrr=$(sed -n 's/^rr version \([0-9.]*\).*/\1/p' "$log" | head -1)
	# The first dotted number on the banner, as in "GNU gdb (Debian 16.3-1) 16.3".
	gotgdb=$(grep -m1 '^GNU gdb' "$log" | grep -oE '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -1 || true)
	if ((rc)) && [[ -z $gotrr || -z $gotgdb ]]; then
		result="FAIL (setup, exit $rc)"
	elif [[ $gotrr != "$rr" || ${gotgdb%%.*} != "$gdb" ]]; then
		result="FAIL (image drift)"
	elif grep -q -- '--- SKIP' "$log"; then
		result="FAIL (skipped tests)"
	elif ((rc)); then
		result="FAIL (exit $rc)"
	else
		result=PASS
	fi
	if [[ $result != PASS ]]; then
		failed=1
		grep -E -- '^ *--- (FAIL|SKIP)|^(E:|Error|rr-test:|panic:)' "$log" >&2 || tail -n 20 "$log" >&2
	fi
	summary+=("${gotrr:-?} | ${gotgdb:-?} | $image | $result")
done

echo
printf '%s\n' "rr | gdb | image | result" "${summary[@]}"
exit "$failed"
