#!/usr/bin/env bash
# Runs every test once, like `make test`, in about half the time on a machine
# with many cores. `go test` runs packages side by side but the tests of one
# package mostly in turn, so the slowest packages set the pace. This splits those
# into shards that run at the same time.
#
# RACE=1 turns on the race detector. NO_SKIP=1 fails if a test is skipped.
# Tests run in random order; a log names its seed (`-test.shuffle N`) at the top.
# SHARDS sets the shards per slow package; with RACE=1 ui/panels gets twice as
# many. At most one process per core runs at a time.
# Logs stay in build/test-fast, which one run at a time may use. Exits non-zero
# if a test or build fails, or if the shards did not run every test of their
# package.
set -um # -m: without job control, bash starts background jobs with SIGINT ignored, which the Ctrl+C tests need
cd "$(dirname "$0")/.." || exit 1

GO=${GO:-go}
TAGS=${TAGS:-novulkan}
slow=(debug headless app toolchain ui/panels) # under internal/; the last two are slow only with RACE=1
cores=$(env -u GOMAXPROCS $GO run scripts/cores.go) || exit 1
SHARDS=${SHARDS:-$((cores / 6))}
SHARDS=$((SHARDS < 1 ? 1 : SHARDS > 4 ? 4 : SHARDS))
flags=(-tags "$TAGS")
[ "${RACE:-}" = 1 ] && flags+=(-race)

out=$PWD/build/test-fast
mkdir -p "$out"
exec 9>"$out/.lock"
flock -n 9 || { echo "test-fast: another run is using build/test-fast"; exit 1; }

# Each job has its own process group, so Ctrl+C reaches only this script.
stop() {
	trap '' INT TERM HUP
	local pid pids
	pids=$(jobs -p)
	for pid in $pids; do kill -TERM -- "-$pid" 2>/dev/null; done
	sleep 1
	for pid in $pids; do kill -KILL -- "-$pid" 2>/dev/null; done
	echo "test-fast: interrupted"
	exit 130
}
trap stop INT TERM HUP

# start NAME COMMAND... runs the command in the background, once fewer than
# $cores others are running, and records its result.
names=()
start() {
	local name=$1
	shift
	names+=("$name")
	echo unfinished >"$out/$name.rc"
	while [ "$(jobs -rp | wc -l)" -ge "$cores" ]; do wait -n; done
	{
		"$@" >"$out/$name.log" 2>&1
		echo $? >"$out/$name.rc"
	} 9>&- &
}

rc=0
# check waits for what was started and prints the log of each failure: all of it
# with NO_SKIP=1, where the log files may be out of reach, or else its end.
check() {
	wait
	local name lines=60
	[ "${NO_SKIP:-}" = 1 ] && lines=+1
	for name in "${names[@]}"; do
		[ "$(<"$out/$name.rc")" = 0 ] && continue
		rc=1
		echo "FAIL $name (full log: build/test-fast/$name.log)"
		grep -vE '^\s*(=== |--- PASS|ok )' "$out/$name.log" | tail -n "$lines"
	done
	names=()
}

mapfile -t rest < <($GO list -tags "$TAGS" ./... | grep -vE "/internal/($(IFS='|'; echo "${slow[*]}"))$")
[ ${#rest[@]} -gt 0 ] || { echo "test-fast: go list found no packages"; exit 1; }

start build $GO test "${flags[@]}" -c -o "$out/" "${slow[@]/#/./internal/}"
check
[ $rc = 0 ] || exit 1

# Under the race detector, every process would otherwise use all cores, and
# tests with a time limit fail.
[ "${RACE:-}" = 1 ] && export GOMAXPROCS=${GOMAXPROCS:-$((cores < 4 ? cores : 4))}

start rest $GO test "${flags[@]}" -count=1 -shuffle=on -v "${rest[@]}"
total=0
logs=()
for p in "${slow[@]}"; do
	name=${p//\//-}
	bin=$out/${p##*/}.test
	mapfile -t tests < <(cd "internal/$p" && "$bin" -test.list . | grep -E '^(Test|Example|Fuzz)')
	[ ${#tests[@]} -gt 0 ] || { echo "FAIL $p: no tests listed"; rc=1; }
	total=$((total + ${#tests[@]}))
	n=$SHARDS
	[ "$p" = ui/panels ] && [ "${RACE:-}" = 1 ] && n=$((SHARDS * 2)) # takes over twice as long as any other
	for ((i = 0; i < n && i < ${#tests[@]}; i++)); do
		shard=()
		for ((j = i; j < ${#tests[@]}; j += n)); do shard+=("${tests[j]}"); done
		start "$name-$i" env -C "internal/$p" "$bin" -test.v -test.shuffle on -test.timeout 10m \
			-test.run "^($(IFS='|'; echo "${shard[*]}"))\$"
		logs+=("$out/$name-$i.log")
	done
done
check

ran=$(cat "${logs[@]}" | grep -cE '^--- (PASS|FAIL|SKIP)')
if [ "$ran" != "$total" ]; then
	rc=1
	echo "FAIL shards ran $ran of $total tests"
fi
skipped=$(cat "${logs[@]}" "$out/rest.log" | grep -cE -- '--- SKIP')
if [ "${NO_SKIP:-}" = 1 ] && [ "$skipped" != 0 ]; then
	rc=1
	echo "FAIL skipped tests count as failures:"
	grep -H -B1 -E -- '--- SKIP' "${logs[@]}" "$out/rest.log" # the reason is on the line before
fi
echo "test-fast: $([ $rc = 0 ] && echo PASS || echo FAIL), $ran/$total sharded tests, $skipped skipped"
exit $rc
