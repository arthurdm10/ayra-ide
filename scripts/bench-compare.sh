#!/usr/bin/env bash
# Times the `make bench` frames of the merge base with BASE and of the working
# tree, and fails if a frame got slower: significant to benchstat (p < 0.01) and
# by more than BENCH_THRESHOLD percent. The two sides take turns, so load that
# comes and goes slows both. Compared with itself, a commit differed by up to 5%
# on a loaded machine and was never significant; the default limit is twice that.
#
# Usage: scripts/bench-compare.sh
# BASE (default main), BENCH_COUNT (default 10) and BENCH_THRESHOLD configure it.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

GO=${GO:-go}
TAGS=${TAGS:-novulkan}
BASE=${BASE:-main}
BENCH_COUNT=${BENCH_COUNT:-10}
BENCH_THRESHOLD=${BENCH_THRESHOLD:-10}
pkg=internal/ui/panels
if ((BENCH_COUNT < 6)); then
	echo "bench-compare: BENCH_COUNT must be at least 6, or benchstat finds no difference" >&2
	exit 1
fi

out=$PWD/build/bench/compare
mkdir -p "$out"
base=$(git merge-base HEAD "$BASE")
tmp=$(mktemp -d)
trap 'git worktree remove --force "$tmp/base" || true; rmdir "$tmp" || true' EXIT
git worktree add --quiet --detach "$tmp/base" "$base"

echo "bench-compare: $(git rev-parse --short "$base") (merge base with $BASE) against the working tree at $(git rev-parse --short HEAD)"
# -trimpath keeps the directory out of the binary: equal sources give equal code.
(cd "$tmp/base" && "$GO" test -c -trimpath -tags "$TAGS" -o "$out/old.test" "./$pkg")
"$GO" test -c -trimpath -tags "$TAGS" -o "$out/new.test" "./$pkg"

: >"$out/old.txt"
: >"$out/new.txt"
# side DIR NAME adds one sample of each benchmark: the fastest of three short runs,
# because other programs only ever make a run slower.
side() {
	(cd "$1/$pkg" && "$out/$2.test" -test.run '^$' -test.bench . -test.benchmem -test.benchtime 200ms -test.count 3) |
		awk '!/^Benchmark/ { print; next }
			!($1 in best) { order[++n] = $1 }
			!($1 in best) || $3 + 0 < best[$1] { best[$1] = $3 + 0; line[$1] = $0 }
			END { for (i = 1; i <= n; i++) print line[order[i]] }' >>"$out/$2.txt"
}
for ((i = 1; i <= BENCH_COUNT; i++)); do
	if ((i % 2)); then
		side "$tmp/base" old
		side "$PWD" new
	else
		side "$PWD" new
		side "$tmp/base" old
	fi
done

benchstat=("$GO" run golang.org/x/perf/cmd/benchstat@latest -alpha 0.01)
"${benchstat[@]}" "old=$out/old.txt" "new=$out/new.txt" | tee "$out/result.txt"
"${benchstat[@]}" -format csv "old=$out/old.txt" "new=$out/new.txt" 2>/dev/null >"$out/result.csv"

# In the CSV, column 6 is the change ("+12.34%", or "~" if not significant).
awk -F, -v max="$BENCH_THRESHOLD" '
	$2 == "sec/op" { timing = 1; next }
	$2 ~ /\/op$|\/s$/ { timing = 0 }
	!timing || $1 == "" || $1 == "geomean" || $6 == "" { next }
	{ compared++ }
	$6 ~ /^\+/ && $6 + 0 > max { slow++; print "bench-compare: slower: " $1 " " $6 " (limit +" max "%)" }
	END {
		if (!compared) { print "bench-compare: no benchmark ran on both sides"; exit 1 }
		if (slow) exit 1
		print "bench-compare: PASS (" compared " benchmarks, limit +" max "%)"
	}' "$out/result.csv"
