package debug

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileLogMessage(t *testing.T) {
	t.Parallel()

	ok := []struct {
		name, msg, format string
		args              []string
	}{
		{"hex and decimal", "rax={$rax} rcx={$rcx:d}", "rax=%#lx rcx=%ld\n", []string{"(unsigned long)($rax)", "(long)($rcx)"}},
		{"string", "s={&msg:s}", "s=%s\n", []string{"(char*)(&msg)"}},
		{"literal braces and percent", "100% {{ok}}", "100%% {ok}\n", nil},
		{"literal backslash", `a\b`, `a\b` + "\n", nil},
		{"no placeholders", "hit", "hit\n", nil},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			format, args, err := CompileLogMessage(tc.msg)
			require.NoError(t, err, "CompileLogMessage(%q)", tc.msg)
			require.Equal(t, tc.format, format, "CompileLogMessage(%q) = %q, %q; want %q, %q", tc.msg, format, args, tc.format, tc.args)
			require.True(t, slices.Equal(args, tc.args), "CompileLogMessage(%q) = %q, %q; want %q, %q", tc.msg, format, args, tc.format, tc.args)
		})
	}

	for _, msg := range []string{"{", "}", "{}", "{$rax:x}", "{\"a\"}", "{$rax\n}", "a\nb", "{ }"} {
		_, _, err := CompileLogMessage(msg)
		assert.Error(t, err, "CompileLogMessage(%q) succeeded, want an error", msg)
	}
}

func TestValidateBreakpoint(t *testing.T) {
	t.Parallel()

	good := []Breakpoint{
		{},
		{Condition: "$rcx == 2", IgnoreCount: 3},
		{LogMessage: "n={$rax}", Disabled: true},
		{Condition: "*(char*)($rsi + 1) == ')'"},
		{TraceID: 1, TraceExprs: strings.Repeat("$rax\n", 7) + "$rax", IgnoreCount: 5},
	}
	for _, bp := range good {
		assert.NoError(t, ValidateBreakpoint(bp), "ValidateBreakpoint(%+v)", bp)
	}
	bad := []Breakpoint{
		{Condition: "($rcx == 2"},
		{Condition: "$rcx == 2)"},
		{Condition: "a[1"},
		{Condition: "a\nb"},
		{Condition: "a\x00b"},
		{IgnoreCount: -1},
		{IgnoreCount: 1_000_001},
		{LogMessage: "{"},
		{Condition: strings.Repeat("x", 257)},
		{LogMessage: strings.Repeat("x", 257)},
		{TraceID: 1, TraceExprs: "$rax", LogMessage: "x"},
		{TraceID: 1},
		{TraceExprs: "$rax"},
		{TraceID: 1, TraceExprs: "$rax\n\n$rcx"},
		{TraceID: 1, TraceExprs: "($rax"},
		{TraceID: 1, TraceExprs: "$rax\r"},
		{TraceID: 1, TraceExprs: strings.Repeat("$rax\n", 8) + "$rax"},
		{TraceID: 1, TraceExprs: strings.Repeat("x", 1025)},
	}
	for _, bp := range bad {
		assert.Error(t, ValidateBreakpoint(bp), "ValidateBreakpoint(%+v) = nil, want an error", bp)
	}
}

func TestBreakInsertCommand(t *testing.T) {
	t.Parallel()

	const file = "/w/a b.s"
	cases := []struct {
		name string
		bp   Breakpoint
		want string
	}{
		{"plain", Breakpoint{File: file, Line: 7}, `-break-insert --source "/w/a b.s" --line 7`},
		{"options", Breakpoint{File: file, Line: 7, Disabled: true, Condition: "$rcx == 2", IgnoreCount: 1},
			`-break-insert -d -c "$rcx == 2" -i 1 --source "/w/a b.s" --line 7`},
		{"logpoint", Breakpoint{File: file, Line: 7, LogMessage: "n={$rax}"},
			`-dprintf-insert --source "/w/a b.s" --line 7 -- "n=%#lx\n" "(unsigned long)($rax)"`},
		{"leading dash logpoint", Breakpoint{File: file, Line: 7, LogMessage: "-rax={$rax}"},
			`-dprintf-insert --source "/w/a b.s" --line 7 -- "-rax=%#lx\n" "(unsigned long)($rax)"`},
		{"disabled conditional logpoint", Breakpoint{File: file, Line: 7, Disabled: true, Condition: "$rax", IgnoreCount: 2, LogMessage: "hi"},
			`-dprintf-insert -d -c "$rax" -i 2 --source "/w/a b.s" --line 7 -- "hi\n"`},
		{"trace", Breakpoint{File: file, Line: 7, IgnoreCount: 2, TraceID: 3, TraceExprs: "(long)$rcx\n$eflags>>6&1"},
			`-dprintf-insert -i 2 --source "/w/a b.s" --line 7 -- "@ayra-ide-trace 3 %#lx %#lx\n" "(unsigned long)((long)$rcx)" "(unsigned long)($eflags>>6&1)"`},
	}
	for _, tc := range cases {
		got, err := breakInsertCommand(tc.bp)
		assert.NoError(t, err, "%s", tc.name)
		assert.Equal(t, tc.want, got, "%s", tc.name)
	}
	_, err := breakInsertCommand(Breakpoint{File: file, Line: 7, Condition: "a\nb"})
	assert.Error(t, err, "breakInsertCommand accepted a condition containing a newline")
}

func TestTraceReader(t *testing.T) {
	t.Parallel()

	var r traceReader
	check := func(what string, hit TraceHit, ok bool, want ...uint64) {
		t.Helper()
		assert.Equal(t, want != nil, ok, "%s = %+v, %v; want values %v", what, hit, ok, want)
		assert.False(t, ok && (hit.ID != 3 || !slices.Equal(hit.Values, want)), "%s = %+v, %v; want values %v", what, hit, ok, want)
	}
	assert.False(t, r.owns("ordinary text\n"), "owns ordinary text")
	hit, ok := r.take("@ayra-ide-trace 3 0x5 0\n")
	check("whole row", hit, ok, 5, 0)

	hit, ok = r.take("@ayra-ide-trace 3 0x5 ")
	check("first half", hit, ok)
	assert.True(t, r.owns("0x6\n"), "does not own the rest of a split row")
	hit, ok = r.take("0x6\n")
	check("split row", hit, ok, 5, 6)

	hit, ok = r.take("@ayra-ide-trace 3 0x4c4946 0x29ae ")
	check("cut row", hit, ok)
	r.drop()
	assert.False(t, r.owns("0x7\n"), "owns text after the cut row was dropped")
}

func TestLogpointStopRecord(t *testing.T) {
	t.Parallel()

	stopped := `^done,threads=[{id="1",target-id="process 1",frame={level="0",addr="0x0000000000401009",func="loop",file="t.s",fullname="/w/t.s",line="9"},state="stopped"}],current-thread-id="1"`
	line, ok := threadStopRecord(stopped, "logpoint-error", nil)
	require.True(t, ok, "threadStopRecord(stopped) = %q, %v", line, ok)
	require.Equal(t, "logpoint-error", extractField(line, "reason"), "threadStopRecord(stopped) = %q, %v", line, ok)
	require.Equal(t, "/w/t.s", extractField(line, "fullname"), "threadStopRecord(stopped) = %q, %v", line, ok)
	require.Equal(t, "9", extractField(line, "line"), "threadStopRecord(stopped) = %q, %v", line, ok)
	running := strings.Replace(stopped, `state="stopped"`, `state="running"`, 1)
	_, ok = threadStopRecord(running, "logpoint-error", nil)
	require.False(t, ok, "a running thread produced a stop record")
	line, ok = threadStopRecord(stopped, "record-stopped", nil)
	require.True(t, ok)
	require.Equal(t, "record-stopped", stopReason(line))
}

// GDB 12, 16 and 18 describe a line that two functions include like this.
func TestBoundAddrs(t *testing.T) {
	const locations = `,locations=[{number="2.1",enabled="y",addr="0x0000000000401001",func="_start",line="1"},{number="2.2",enabled="y",addr="0x0000000000401011",func="f",line="1"}]}`
	for name, tc := range map[string]struct {
		line string
		want []uint64
	}{
		"one":      {`^done,bkpt={number="1",type="breakpoint",enabled="y",addr="0x0000000000401010",func="_start",times="0"}`, []uint64{0x401010}},
		"multiple": {`^done,bkpt={number="2",type="dprintf",enabled="y",addr="<MULTIPLE>",times="0",script={"printf \"x,addr=\\\"0x12\\\"\\n\""}` + locations, []uint64{0x401001, 0x401011}},
		"pending":  {`^done,bkpt={number="3",type="breakpoint",enabled="y",addr="<PENDING>",pending="a.s:1"}`, nil},
	} {
		assert.Equal(t, tc.want, boundAddrs(tc.line), name)
	}
}
