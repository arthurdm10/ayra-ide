#!/usr/bin/env bash
# Runs every test once, like `make test`, in about half the time on a machine
# with many cores. `go test` runs packages side by side but the tests of one
# package mostly in turn, so the slowest packages set the pace. This splits those
# into shards that run at the same time.
#
# RACE=1 turns on the race detector. NO_SKIP=1 fails if a test is skipped.
# SHARDS sets the shards per slow package; ui/panels gets twice as many.
# Logs stay in build/test-fast. Exits non-zero if a test or build fails, or if
# the shards did not run every test of their package.
set -um # -m: without job control, bash starts background jobs with SIGINT ignored, which the Ctrl+C tests need
cd "$(dirname "$0")/.." || exit 1

GO=${GO:-go}
TAGS=${TAGS:-novulkan}
slow=(debug headless app toolchain ui/panels) # under internal/; the last two are slow only with RACE=1
cores=$(nproc 2>/dev/null || echo 4)
SHARDS=${SHARDS:-$((cores / 6))}
SHARDS=$((SHARDS < 1 ? 1 : SHARDS > 4 ? 4 : SHARDS))
# Every process would otherwise use all cores, and tests with a time limit fail.
export GOMAXPROCS=${GOMAXPROCS:-$((cores < 4 ? cores : 4))}
flags=(-tags "$TAGS")
[ -n "${RACE:-}" ] && flags+=(-race)

out=$PWD/build/test-fast
mkdir -p "$out"

# start NAME COMMAND... runs the command in the background and records its result.
names=()
start() {
	local name=$1
	shift
	names+=("$name")
	echo unfinished >"$out/$name.rc"
	{
		"$@" >"$out/$name.log" 2>&1
		echo $? >"$out/$name.rc"
	} &
}

rc=0
# check waits for what was started and prints the log of each failure.
check() {
	wait
	local name
	for name in "${names[@]}"; do
		[ "$(<"$out/$name.rc")" = 0 ] && continue
		rc=1
		echo "FAIL $name (full log: build/test-fast/$name.log)"
		grep -vE '^\s*(=== |--- PASS|ok )' "$out/$name.log" | tail -n 60
	done
	names=()
}

mapfile -t rest < <($GO list -tags "$TAGS" ./... | grep -vE "/internal/($(IFS='|'; echo "${slow[*]}"))$")
[ ${#rest[@]} -gt 0 ] || { echo "test-fast: go list found no packages"; exit 1; }

for p in "${slow[@]}"; do
	name=${p//\//-}
	start "build-$name" $GO test "${flags[@]}" -c -o "$out/$name.test" "./internal/$p"
done
check
[ $rc = 0 ] || exit 1

start rest $GO test "${flags[@]}" -count=1 -v "${rest[@]}"
total=0
logs=()
for p in "${slow[@]}"; do
	name=${p//\//-}
	mapfile -t tests < <(cd "internal/$p" && "$out/$name.test" -test.list . | grep -E '^(Test|Example|Fuzz)')
	[ ${#tests[@]} -gt 0 ] || { echo "FAIL $p: no tests listed"; rc=1; }
	total=$((total + ${#tests[@]}))
	n=$SHARDS
	[ "$p" = ui/panels ] && n=$((SHARDS * 2)) # takes over twice as long as any other
	for ((i = 0; i < n && i < ${#tests[@]}; i++)); do
		shard=()
		for ((j = i; j < ${#tests[@]}; j += n)); do shard+=("${tests[j]}"); done
		start "$name-$i" env -C "internal/$p" "$out/$name.test" -test.v -test.timeout 10m \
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
if [ -n "${NO_SKIP:-}" ] && [ "$skipped" != 0 ]; then
	rc=1
	echo "FAIL skipped tests count as failures:"
	cat "${logs[@]}" "$out/rest.log" | grep -E -- '--- SKIP'
fi
echo "test-fast: $([ $rc = 0 ] && echo PASS || echo FAIL), $ran/$total sharded tests, $skipped skipped"
exit $rc
