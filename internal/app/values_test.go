package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func hexValue(expr string) workspace.SavedValue {
	return workspace.SavedValue{Expr: expr, Type: ValueHex}
}

func TestCompileValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		expr, typ string
		want      valueQuery
	}{
		{"rsi", ValueHex, valueQuery{"(long)$rsi", 64, false}},
		{"eax", ValueSigned, valueQuery{"(long)$rax&0xffffffff", 32, false}},
		{"ZF", ValueUnsigned, valueQuery{"$eflags>>6&1", 1, false}},
		{"[msg]", ValueHex, valueQuery{"*(unsigned long*)((long)&msg)", 64, false}},
		{"byte [rsi]", ValueSigned, valueQuery{"*(unsigned char*)((long)$rsi)", 8, false}},
		{"&msg", ValueHex, valueQuery{"(long)&msg", 64, false}},
		{"$rax * 2", ValueHex, valueQuery{"$rax * 2", 64, true}},

		{"rsi", ValueString, valueQuery{"(long)$rsi", 64, false}},
		{"[rsi+8]", ValueString, valueQuery{"((long)$rsi+8)", 64, false}},
		{"8(%rsi)", ValueString, valueQuery{"(8+(long)$rsi)", 64, false}},
		{"[msg]", ValueString, valueQuery{"((long)&msg)", 64, false}},
		{"&msg", ValueString, valueQuery{"(long)&msg", 64, false}},
		{"msg", ValueString, valueQuery{"(long)&msg", 64, false}},
		{"*(char**)$rsp", ValueString, valueQuery{"*(char**)$rsp", 64, true}},
	} {
		got, err := compileValue(workspace.SavedValue{Expr: tc.expr, Type: tc.typ})
		if assert.NoError(t, err, "%s as %s", tc.expr, tc.typ) {
			assert.Equal(t, tc.want, got, "%s as %s", tc.expr, tc.typ)
		}
	}
	got, err := compileValue(workspace.SavedValue{Expr: "arr", Type: ValueArray, Count: MaxValueElements, Size: 8})
	require.NoError(t, err)
	assert.Equal(t, "(long)&arr", got.expr)
}

func TestSetValueRefuses(t *testing.T) {
	t.Parallel()
	c := newTestController(t, config.DefaultConfig(), nil, &fakeDebugEngine{available: true})
	require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rsi")))
	require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rdi")))
	for _, tc := range []struct {
		v    workspace.SavedValue
		want string
	}{
		{hexValue("msg"), "write [msg] for its value or &msg for its address"},
		{hexValue(""), "write a register"},
		{hexValue("rax, rbx"), "one expression"},
		{hexValue("xmm0"), "registers up to 64 bits"},
		{workspace.SavedValue{Expr: "xmm0", Type: ValueString}, "registers up to 64 bits"},
		{hexValue("$rax = 1"), "must not assign"},
		{hexValue("$rax += 1"), "must not assign"},
		{hexValue("$rax++"), "must not use ++"},
		{hexValue("$_shell(1)"), "must not use $_shell"},
		{hexValue(strings.Repeat("r", maxValueExpr+1)), "longer than"},
		{workspace.SavedValue{Expr: "rax", Type: "float"}, "unknown type"},
		{workspace.SavedValue{Expr: "ZF", Type: ValueString}, "holds no address"},
		{workspace.SavedValue{Expr: "al", Type: ValueArray, Count: 1, Size: 1}, "holds no address"},
		{workspace.SavedValue{Expr: "rsi", Type: ValueArray, Count: 0, Size: 1}, "1 to 64 elements"},
		{workspace.SavedValue{Expr: "rsi", Type: ValueArray, Count: MaxValueElements + 1, Size: 1}, "1 to 64 elements"},
		{workspace.SavedValue{Expr: "rsi", Type: ValueArray, Count: 1, Size: 3}, "1, 2, 4 or 8 bytes"},
		{hexValue(" rsi "), "already in the list"},
	} {
		assert.ErrorContains(t, c.SetValue(workspace.SavedValue{}, tc.v), tc.want, "%+.40v", tc.v)
	}
	require.ErrorContains(t, c.SetValue(hexValue("rdi"), hexValue("rsi")), "already in the list")
	assert.Equal(t, []string{"rsi", "rdi"}, valueExprs(c))

	require.NoError(t, c.SetValue(hexValue("rsi"), workspace.SavedValue{Expr: "rsi", Type: ValueSigned, Count: 3, Size: 4}))
	assert.Equal(t, workspace.SavedValue{Expr: "rsi", Type: ValueSigned}, c.Snapshot().Values[0].SavedValue, "edited in place")
	c.RemoveValue(hexValue("rsi"))
	assert.Len(t, c.Snapshot().Values, 2, "no such entry any more")

	for i := range MaxValues - 2 {
		require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue(fmt.Sprintf("[rsi+%d]", i))))
	}
	require.ErrorContains(t, c.SetValue(workspace.SavedValue{}, hexValue("rbp")), "32 values at most")
	require.NoError(t, c.SetValue(hexValue("rdi"), hexValue("rbp")), "an edit adds none")
	c.RemoveValue(hexValue("rbp"))
	assert.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rbx")))
}

func valueExprs(c *Controller) []string {
	var out []string
	for _, e := range c.Snapshot().Values {
		out = append(out, e.Expr)
	}
	return out
}

// valueSession starts a session stopped at its entry, which reads values with
// eval, and returns once they are read.
func valueSession(t *testing.T, eval func(expr string) (uint64, error), exprs ...string) (*Controller, *fakeDebugEngine) {
	t.Helper()
	dbg := &fakeDebugEngine{available: true, evalFn: eval}
	c := gasFake(t, dbg)
	for _, expr := range exprs {
		require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue(expr)))
	}
	startValueSession(t, c, dbg)
	return c, dbg
}

func startValueSession(t *testing.T, c *Controller, dbg *fakeDebugEngine) {
	t.Helper()
	starts := dbg.startCalls.Load()
	c.StartDebug("nop", activeTab(c))
	waitUntil(t, 2*time.Second, "start", func() bool { return dbg.startCalls.Load() == starts+1 && !c.Snapshot().Busy })
	sendValueStop(t, c, dbg, "entry")
}

func sendValueStop(t *testing.T, c *Controller, dbg *fakeDebugEngine, reason string) {
	t.Helper()
	c.mu.Lock()
	seq := c.valueSeq
	c.mu.Unlock()
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: reason}})
	waitUntil(t, 2*time.Second, "values read", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.valueSeq > seq && c.valueDone == c.valueSeq
	})
}

// valueRow is an entry as a list shows it: a mark, then the value or the error.
func valueRow(e ValueEntry) string {
	mark := " "
	if e.Changed {
		mark = "*"
	}
	return mark + e.Expr + "=" + e.Text + e.Err
}

func valueRows(c *Controller) []string {
	var out []string
	for _, e := range c.Snapshot().Values {
		out = append(out, valueRow(e))
	}
	return out
}

func TestValuesMarkChangesSinceTheLastStop(t *testing.T) {
	var rax, rbx atomic.Uint64
	rax.Store(1)
	c, dbg := valueSession(t, func(expr string) (uint64, error) {
		switch expr {
		case "(long)$rax":
			return rax.Load(), nil
		case "(long)$rbx":
			return rbx.Load(), nil
		}
		return 0, errors.New("cannot access memory at address 0x0")
	}, "[rcx]", "rax", "rbx")
	const dead = " [rcx]=cannot access memory at address 0x0"
	assert.Equal(t, []string{dead, " rax=0x1", " rbx=0x0"}, valueRows(c), "nothing to compare with at the first stop")

	rax.Store(2)
	sendValueStop(t, c, dbg, "end-stepping-range")
	assert.Equal(t, []string{dead, "*rax=0x2", " rbx=0x0"}, valueRows(c))

	// A register the user writes changes since the stop before, not since now.
	rbx.Store(7)
	sendValueStop(t, c, dbg, "refresh")
	assert.Equal(t, []string{dead, "*rax=0x2", "*rbx=0x7"}, valueRows(c))

	assert.Equal(t, "  [rcx] [hex] error: cannot access memory at address 0x0\n* rax [hex] 0x2\n* rbx [hex] 0x7\n", FormatValuesText(c.Snapshot().Values))

	c.RemoveValue(hexValue("[rcx]"))
	waitUntil(t, 2*time.Second, "read again", func() bool { return !c.Snapshot().ValuesPending })
	assert.Equal(t, []string{"*rax=0x2", "*rbx=0x7"}, valueRows(c), "the marks stay with their entries")

	sendValueStop(t, c, dbg, "end-stepping-range")
	assert.Equal(t, []string{" rax=0x2", " rbx=0x7"}, valueRows(c))

	// A new session has no stop before its first.
	c.StopDebug()
	assert.Equal(t, []string{" rax=", " rbx="}, valueRows(c), "no values without a session")
	rax.Store(3)
	startValueSession(t, c, dbg)
	assert.Equal(t, []string{" rax=0x3", " rbx=0x7"}, valueRows(c))
}

func TestValuesReadAgainAfterAMemoryWrite(t *testing.T) {
	var cell atomic.Uint64
	c, _ := valueSession(t, func(string) (uint64, error) { return cell.Load(), nil }, "[rsi]")
	cell.Store(5)
	c.WriteMemoryBytes(0x1000, []byte{5})
	waitUntil(t, 2*time.Second, "new value", func() bool { return c.Snapshot().Values[0].Text == "0x5" })
	cell.Store(6)
	c.WriteMemoryExpr("0x1000", "06")
	waitUntil(t, 2*time.Second, "new value", func() bool { return c.Snapshot().Values[0].Text == "0x6" })
}

func TestLateValuesAreDropped(t *testing.T) {
	for name, next := range map[string]func(t *testing.T, c *Controller, dbg *fakeDebugEngine){
		"new stop": func(t *testing.T, c *Controller, dbg *fakeDebugEngine) {
			sendValueStop(t, c, dbg, "end-stepping-range")
		},
		"refresh": func(t *testing.T, c *Controller, dbg *fakeDebugEngine) {
			sendValueStop(t, c, dbg, "refresh")
		},
		"new session": func(t *testing.T, c *Controller, dbg *fakeDebugEngine) {
			c.StopDebug()
			startValueSession(t, c, dbg)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var hold atomic.Bool
			entered, gate := make(chan struct{}), make(chan struct{})
			c, dbg := valueSession(t, func(expr string) (uint64, error) {
				if expr != "rsp" && hold.CompareAndSwap(true, false) { // rsp is the Memory view's
					entered <- struct{}{}
					<-gate
					return 0xBAD, nil
				}
				return 1, nil
			}, "rax")
			hold.Store(true)
			dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "end-stepping-range"}})
			<-entered
			assert.True(t, c.Snapshot().ValuesPending)
			next(t, c, dbg)
			close(gate)
			assert.Never(t, func() bool { return c.Snapshot().Values[0].Text != "0x1" }, 50*time.Millisecond, time.Millisecond)
		})
	}
}

// What a running program gives is no answer, and no error of the entry either.
func TestValuesAreNotReadWhileRunning(t *testing.T) {
	var running atomic.Bool
	var calls atomic.Int32
	c, dbg := valueSession(t, func(expr string) (uint64, error) {
		if expr != "rsp" { // the Memory view's
			calls.Add(1)
		}
		if running.Load() {
			return 0, debug.ErrRunning
		}
		return 1, nil
	}, "rax", "rbx")
	running.Store(true)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "refresh"}})
	waitUntil(t, 2*time.Second, "a refused read", func() bool { return calls.Load() == 3 })
	c.StepDebug("continue")
	require.Equal(t, DebugRunning, c.Snapshot().DebugState)
	require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rcx")))
	assert.Equal(t, []string{" rax=0x1", " rbx=0x1", " rcx="}, valueRows(c))
	assert.EqualValues(t, 3, calls.Load())

	running.Store(false)
	sendValueStop(t, c, dbg, "breakpoint-hit")
	assert.Equal(t, []string{" rax=0x1", " rbx=0x1", " rcx=0x1"}, valueRows(c))
}

// A resume that fails brings no stop, so the read it cut short has to run again.
func TestValuesAreReadAfterAFailedResume(t *testing.T) {
	var hold atomic.Bool
	entered, gate, refuse := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c, dbg := valueSession(t, func(expr string) (uint64, error) {
		if expr == "rsp" { // the Memory view's
			return 0, nil
		}
		if hold.CompareAndSwap(true, false) {
			entered <- struct{}{}
			<-gate
		}
		return 2, nil
	}, "rax", "rbx")
	dbg.contFn = func() error { <-refuse; return debug.ErrNoHistory }
	hold.Store(true)
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{StopReason: "end-stepping-range"}})
	<-entered
	c.StepDebug("continue")
	require.Equal(t, DebugRunning, c.Snapshot().DebugState)
	close(gate)
	time.Sleep(20 * time.Millisecond) // the read sees the running program and gives up
	close(refuse)
	waitUntil(t, 2*time.Second, "values read", func() bool {
		s := c.Snapshot()
		return s.DebugState == DebugStopped && !s.ValuesPending
	})
	assert.Equal(t, []string{" rax=0x2", " rbx=0x2"}, valueRows(c))
}

func TestStringAndArrayText(t *testing.T) {
	t.Parallel()
	mem := func(data string, valid int) *fakeDebugEngine {
		return &fakeDebugEngine{readMemRangeFn: func(addr uint64, n int) (debug.MemoryRegion, error) {
			r := debug.MemoryRegion{Address: addr, Data: make([]byte, n), Valid: make([]bool, n)}
			copy(r.Data, data)
			for i := range min(valid, n) {
				r.Valid[i] = true
			}
			return r, nil
		}}
	}
	full := strings.Repeat("a", maxValueString)
	for _, tc := range []struct {
		data  string
		valid int
		want  string
	}{
		{"hé\n\x1b\u202e", 4096, `"hé\n\x1b\u202e"`},
		{"", 4096, `""`},
		{full, 4096, `"` + full + `"`},
		{full + "b", 4096, `"` + full + `"… (first 256 bytes)`},
		{"abc", 2, `"ab"… (unreadable from 0x1002)`},
	} {
		got, err := stringAt(mem(tc.data, tc.valid), 0x1000)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
	_, err := stringAt(mem("", 0), 0x1000)
	require.ErrorContains(t, err, "cannot read memory at 0x1000")

	words := "\x01\x00\xff\xff\x00\x80"
	got, err := arrayAt(mem(words, 4096), 0x1000, 3, 2)
	require.NoError(t, err)
	assert.Equal(t, "[1, -1, -32768]", got)
	got, err = arrayAt(mem(words, 3), 0x1000, 3, 2)
	require.NoError(t, err)
	assert.Equal(t, "[1, ??, ??]", got)
	_, err = arrayAt(mem("", 0), 0x1000, 3, 2)
	require.ErrorContains(t, err, "cannot read memory at 0x1000")
}

func TestValuesAreSavedBesideBreakpoints(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\nret\n"})
	other := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	arr := workspace.SavedValue{Expr: "arr", Type: ValueArray, Count: 4, Size: 8}

	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	require.NoError(t, c.SetValue(workspace.SavedValue{}, arr))
	c.Close()
	assert.Equal(t, []workspace.SavedValue{arr}, savedState(t, session, root).Values, "without any breakpoint")

	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	require.Equal(t, []ValueEntry{{SavedValue: arr, Kind: "4 × 8B"}}, c.Snapshot().Values)
	c.ToggleBreakpoint("main.s", 0)
	c.saveBreakpoints()
	assert.Equal(t, []workspace.SavedValue{arr}, savedState(t, session, root).Values, "after a breakpoint was saved")

	require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rsi")))
	openFolderAndWait(t, c, other)
	assert.Empty(t, c.Snapshot().Values, "another folder")
	state := savedState(t, session, root)
	assert.Equal(t, []workspace.SavedValue{arr, hexValue("rsi")}, state.Values)
	assert.Len(t, state.Breakpoints["main.s"], 1, "after a value was saved")

	openFolderAndWait(t, c, root)
	c.RemoveValue(arr)
	c.RemoveValue(hexValue("rsi"))
	c.ToggleBreakpoint("main.s", 0)
	c.Close()
	assert.Equal(t, workspace.FolderState{Folder: root}, savedState(t, session, root), "nothing is left in the file")
}

func TestLoadingValuesFromAFile(t *testing.T) {
	many := strings.Repeat(`{"expr": "[rsi+1]", "type": "hex"}, {"expr": "$rax = 1", "type": "hex"}, {"expr": "`+strings.Repeat("a", 1000)+`", "type": "hex"},`, 500)
	for i := range 2 * MaxValues {
		many += fmt.Sprintf(`{"expr": "[rdi+%d]", "type": "string"},`, i)
	}
	for name, tc := range map[string]struct {
		values string
		want   int
		log    string
	}{
		"before this feature": {``, 0, ""},
		"not valid": {`, "values": [{"expr": "rax", "type": "hex"}, {"expr": "msg", "type": "hex"}, {"expr": "rsi", "type": "array", "count": 1000000000, "size": 8},
			{"expr": "rsi", "type": "array", "count": -1, "size": 8}, {"expr": "rsi"}, {}]`, 1, "dropped 5 watched values"},
		"too many": {`, "values": [` + strings.TrimSuffix(many, ",") + `]`, MaxValues, "dropped 1532 watched values"},
	} {
		t.Run(name, func(t *testing.T) {
			session := newSessionPath(t)
			root := sourceFolder(t, map[string]string{"main.s": "nop\n"})
			path := workspace.FolderStatePath(session, root)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			body := fmt.Sprintf(`{"folder": %q, "breakpoints": {"main.s": [{"line": 1, "text": "nop"}]}%s}`, root, tc.values)
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			c := sessionController(t, session)
			openFolderAndWait(t, c, root)
			assert.Len(t, c.Snapshot().Values, tc.want)
			assert.True(t, c.HasBreakpoint("main.s", 0), "the breakpoints are kept")
			assert.Contains(t, logText(c), tc.log)
			assert.Less(t, len(logText(c)), 1000)
		})
	}
}

func TestValuesOfALessonAreNotSaved(t *testing.T) {
	dir := t.TempDir()
	session := filepath.Join(dir, "session.json")
	c, _ := newTutorialController(t, filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json"), 55, &fakeDebugEngine{available: true})
	c.SetSessionPath(session)
	root := startLessonAndWait(t, c, "first-steps", "loops-debugging", "gas").WorkspaceRoot
	require.NoError(t, c.SetValue(workspace.SavedValue{}, hexValue("rcx")))
	assert.Len(t, c.Snapshot().Values, 1)
	c.Close()
	assert.NoFileExists(t, workspace.FolderStatePath(session, root))
}
