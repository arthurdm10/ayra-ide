package app

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
)

func TestLaunchBreakpoints(t *testing.T) {
	const root = "/ws"
	lines := func(ls ...int) map[int]BreakpointOptions {
		m := make(map[int]BreakpointOptions, len(ls))
		for _, l := range ls {
			m[l] = BreakpointOptions{}
		}
		return m
	}
	tests := []struct {
		name      string
		bps       map[string]map[int]BreakpointOptions
		builtID   string
		builtPath string
		want      []debug.Breakpoint
	}{
		{
			name:      "dirty built doc maps to the temp path",
			bps:       map[string]map[int]BreakpointOptions{"main.s": lines(7, 3)},
			builtID:   "main.s",
			builtPath: "/tmp/ayra-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/ayra-ide-1/main.s", Line: 3}, {File: "/tmp/ayra-ide-1/main.s", Line: 7}},
		},
		{
			name:      "clean built doc maps to root/ID",
			bps:       map[string]map[int]BreakpointOptions{"src/main.s": lines(4)},
			builtID:   "src/main.s",
			builtPath: "/ws/src/main.s",
			want:      []debug.Breakpoint{{File: "/ws/src/main.s", Line: 4}},
		},
		{
			name:      "include doc maps to root/inc/lib.inc",
			bps:       map[string]map[int]BreakpointOptions{"main.s": lines(3), "inc/lib.inc": lines(2)},
			builtID:   "main.s",
			builtPath: "/tmp/ayra-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/ayra-ide-1/main.s", Line: 3}, {File: "/ws/inc/lib.inc", Line: 2}},
		},
		{
			name:      "unbuilt scratch doc is skipped",
			bps:       map[string]map[int]BreakpointOptions{"scratch:1": lines(5), "scratch:2": lines(1)},
			builtID:   "scratch:2",
			builtPath: "/tmp/ayra-ide-2/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/ayra-ide-2/main.s", Line: 1}},
		},
		{
			name:      "empty set gives nil",
			bps:       map[string]map[int]BreakpointOptions{},
			builtID:   "main.s",
			builtPath: "/ws/main.s",
			want:      nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := launchBreakpoints(tt.bps, sameLine, tt.builtID, tt.builtPath, root, nil)
			require.True(t, slices.Equal(got, tt.want), "launchBreakpoints() = %v, want %v", got, tt.want)
			require.False(t, tt.want == nil && got != nil, "launchBreakpoints() = %#v, want nil", got)
		})
	}
}

func TestDocForFile(t *testing.T) {
	const (
		root      = "/ws"
		builtID   = "main.s"
		builtPath = "/tmp/ayra-ide-1/main.s"
	)
	tests := []struct {
		name   string
		file   string
		wantID string
		wantOK bool
	}{
		{"temp path maps to the built ID", "/tmp/ayra-ide-1/main.s", "main.s", true},
		{"include under root", "/ws/inc/lib.inc", "inc/lib.inc", true},
		{"unclean include under root", "/ws/inc/../inc/lib.inc", "inc/lib.inc", true},
		{"file outside root", "/usr/lib/x.s", "", false},
		{"root itself", "/ws", "", false},
		{"no source", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := docForFile(tt.file, builtID, builtPath, root, nil)
			require.Equal(t, tt.wantID, id, "docForFile(%q)", tt.file)
			require.Equal(t, tt.wantOK, ok, "docForFile(%q)", tt.file)
		})
	}
}

func TestLaunchBreakpointsCopiesOptions(t *testing.T) {
	bps := map[string]map[int]BreakpointOptions{"main.s": {
		4: {Disabled: true, Condition: "$rcx == 2", IgnoreCount: 3, LogMessage: "n={$rax}"},
	}}
	got := launchBreakpoints(bps, sameLine, "main.s", "/tmp/x/main.s", "/ws", nil)
	want := []debug.Breakpoint{{File: "/tmp/x/main.s", Line: 4, Disabled: true, Condition: "$rcx == 2", IgnoreCount: 3, LogMessage: "n={$rax}"}}
	require.True(t, slices.Equal(got, want), "launchBreakpoints() = %+v, want %+v", got, want)
}

// startBreakpointSession starts a debug session on a scratch tab and returns
// the controller, its backend and the fake engine.
func startBreakpointSession(t *testing.T, dbg *fakeDebugEngine) (*Controller, *fakeBackend) {
	t.Helper()
	if dbg.startEvents == nil {
		dbg.startEvents = stoppedAt(debug.Snapshot{Line: 1})
	}
	return startStoppedSession(t, dbg)
}

func TestSetBreakpointOptionsSyncsEngine(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl, backend := startBreakpointSession(t, dbg)
	id := ctrl.Snapshot().ActiveTabID

	opts := BreakpointOptions{Condition: "$rcx == 2", IgnoreCount: 1}
	require.NoError(t, ctrl.SetBreakpointOptions(id, 4, opts), "SetBreakpointOptions")
	want := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 5, Condition: "$rcx == 2", IgnoreCount: 1}}
	waitUntil(t, 2*time.Second, "engine receives the options", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(got, want)
	})
	got, ok := ctrl.BreakpointAt(id, 4)
	require.True(t, ok, "BreakpointAt = %+v, %v; want %+v", got, ok, opts)
	require.Equal(t, opts, got, "BreakpointAt = %+v, %v; want %+v", got, ok, opts)
	require.Equal(t, opts, ctrl.Snapshot().BreakpointOpts[5], "Snapshot().BreakpointOpts[5]")
}

func TestSetBreakpointOptionsCreatesBreakpoint(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	require.NoError(t, ctrl.SetBreakpointOptions(id, 2, BreakpointOptions{Condition: "1"}), "SetBreakpointOptions")
	require.True(t, ctrl.HasBreakpoint(id, 2), "no breakpoint was created on the line")
}

func TestSetBreakpointOptionsRejectsInvalid(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	good := BreakpointOptions{Condition: "$rax == 1"}
	require.NoError(t, ctrl.SetBreakpointOptions(id, 2, good), "SetBreakpointOptions")
	require.Error(t, ctrl.SetBreakpointOptions(id, 2, BreakpointOptions{LogMessage: "{"}), "SetBreakpointOptions accepted an unclosed log placeholder")
	got, _ := ctrl.BreakpointAt(id, 2)
	require.Equal(t, good, got, "stored options = %+v after a rejected save, want %+v", got, good)
}

func TestToggleBreakpointEnabled(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID

	ctrl.ToggleBreakpointEnabled(id, 3) // no breakpoint: no-op
	require.False(t, ctrl.HasBreakpoint(id, 3), "ToggleBreakpointEnabled created a breakpoint")
	opts := BreakpointOptions{Condition: "$rax", IgnoreCount: 2}
	require.NoError(t, ctrl.SetBreakpointOptions(id, 3, opts))
	ctrl.ToggleBreakpointEnabled(id, 3)
	got, _ := ctrl.BreakpointAt(id, 3)
	require.True(t, got.Disabled, "after disable = %+v", got)
	require.Equal(t, "$rax", got.Condition, "after disable = %+v", got)
	require.Equal(t, 2, got.IgnoreCount, "after disable = %+v", got)
	ctrl.ToggleBreakpointEnabled(id, 3)
	got, _ = ctrl.BreakpointAt(id, 3)
	require.Equal(t, opts, got, "after enable")
}

func TestToggleBreakpointDropsOptions(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	require.NoError(t, ctrl.SetBreakpointOptions(id, 1, BreakpointOptions{Condition: "$rax"}))
	ctrl.ToggleBreakpoint(id, 1)
	require.False(t, ctrl.HasBreakpoint(id, 1), "ToggleBreakpoint did not remove the breakpoint")
	ctrl.ToggleBreakpoint(id, 1)
	got, ok := ctrl.BreakpointAt(id, 1)
	require.True(t, ok, "re-created breakpoint = %+v, %v; want zero options", got, ok)
	require.Equal(t, BreakpointOptions{}, got, "re-created breakpoint = %+v, %v; want zero options", got, ok)
}

func TestDisabledBreakpointExcludedFromEffectiveAddrs(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl, backend := startBreakpointSession(t, dbg)
	id := ctrl.Snapshot().ActiveTabID
	ctrl.ToggleBreakpoint(id, 4)

	src := filepath.Join(backend.lastWorkDir(), "main.s")
	dbg.send(debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{
		Line: 5, RIP: 0x401004,
		BreakpointAddrs: []uint64{0x401004},
		Disasm:          []debug.DisasmLine{{Address: 0x401004, File: src, Line: 5}},
	}})
	waitUntil(t, 2*time.Second, "stop delivered", func() bool { return ctrl.Snapshot().Debug.RIP == 0x401004 })
	got := ctrl.Snapshot().Debug.BreakpointAddrs
	require.Equal(t, []uint64{0x401004}, got, "BreakpointAddrs = %v, want the enabled breakpoint", got)
	ctrl.ToggleBreakpointEnabled(id, 4)
	got = ctrl.Snapshot().Debug.BreakpointAddrs
	require.Empty(t, got, "BreakpointAddrs = %v, want none for a disabled breakpoint", got)
}

func TestRenameFileKeepsBreakpointOptions(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, _ := newBreakpointWorkspace(t, dbg)
	opts := BreakpointOptions{Condition: "$rax == 1", IgnoreCount: 2, LogMessage: "x"}
	require.NoError(t, ctrl.OpenFile("lib.inc"))
	require.NoError(t, ctrl.SetBreakpointOptions("lib.inc", 1, opts))
	require.NoError(t, ctrl.RenameFile("lib.inc", "util.inc"), "RenameFile")
	got, ok := ctrl.BreakpointAt("util.inc", 1)
	require.True(t, ok, "BreakpointAt after rename = %+v, %v; want %+v", got, ok, opts)
	require.Equal(t, opts, got, "BreakpointAt after rename = %+v, %v; want %+v", got, ok, opts)
}

func TestCheckBreakpointLive(t *testing.T) {
	t.Run("idle", func(t *testing.T) {
		ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()
		seq := ctrl.CheckBreakpointLive(BreakpointOptions{Condition: "$rax == 1"})
		require.Equal(t, BreakpointCheck{Seq: seq}, ctrl.Snapshot().BreakpointCheck, "valid draft")
		seq = ctrl.CheckBreakpointLive(BreakpointOptions{LogMessage: "{"})
		got := ctrl.Snapshot().BreakpointCheck
		require.Equal(t, seq, got.Seq, "invalid draft: %+v, want a static error with Seq %d", got, seq)
		require.NotEmpty(t, got.Err, "invalid draft: %+v, want a static error with Seq %d", got, seq)
		require.False(t, got.Live, "invalid draft: %+v, want a static error with Seq %d", got, seq)
	})

	t.Run("stopped", func(t *testing.T) {
		dbg := &fakeDebugEngine{available: true, evalFn: func(expr string) (uint64, error) {
			if strings.Contains(expr, "nosuch") {
				return 0, errors.New(`No symbol "nosuch" in current context.`)
			}
			return 1, nil
		}}
		ctrl, _ := startBreakpointSession(t, dbg)

		seq := ctrl.CheckBreakpointLive(BreakpointOptions{LogMessage: "{nosuch}"})
		waitUntil(t, 2*time.Second, "live check answers", func() bool {
			return ctrl.Snapshot().BreakpointCheck.Seq == seq && ctrl.Snapshot().BreakpointCheck.Live
		})
		got := ctrl.Snapshot().BreakpointCheck
		require.Contains(t, got.Err, "nosuch", "Err = %q, want the engine's message", got.Err)

		seq = ctrl.CheckBreakpointLive(BreakpointOptions{Condition: "$rcx == 2"})
		waitUntil(t, 2*time.Second, "live check passes", func() bool {
			return ctrl.Snapshot().BreakpointCheck.Seq == seq && ctrl.Snapshot().BreakpointCheck.Live
		})
		got = ctrl.Snapshot().BreakpointCheck
		require.Empty(t, got.Err, "Err = %q for a valid condition", got.Err)
	})
}

// A draft is evaluated while it is typed, so one that would change the program
// must not reach the debugger, nor be saved.
func TestBreakpointOptionsMustNotChangeProgram(t *testing.T) {
	var evals atomic.Int32
	dbg := &fakeDebugEngine{available: true, evalFn: func(string) (uint64, error) {
		evals.Add(1)
		return 1, nil
	}}
	ctrl, _ := startBreakpointSession(t, dbg)
	id := activeTab(ctrl)
	evals.Store(0)
	for _, opts := range []BreakpointOptions{
		{Condition: "$rax = 77"},
		{Condition: "$rax++"},
		{LogMessage: "rax {$rax = 77}"},
	} {
		ctrl.CheckBreakpointLive(opts)
		require.Contains(t, ctrl.Snapshot().BreakpointCheck.Err, "must not", "%+v", opts)
		require.ErrorContains(t, ctrl.SetBreakpointOptions(id, 1, opts), "must not", "%+v", opts)
	}
	ctrl.Close() // waits for the checks
	require.Zero(t, evals.Load(), "the debugger evaluated a refused draft")
}

// A condition may call a function; only the check while typing leaves it out.
func TestBreakpointConditionMayCall(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, evalFn: func(expr string) (uint64, error) {
		if strings.Contains(expr, "f()") {
			return 0, debug.ErrMayCall
		}
		return 0, errors.New("no such symbol")
	}}
	ctrl, _ := startBreakpointSession(t, dbg)
	check := func(opts BreakpointOptions) BreakpointCheck {
		seq := ctrl.CheckBreakpointLive(opts)
		waitUntil(t, 2*time.Second, "live check", func() bool {
			got := ctrl.Snapshot().BreakpointCheck
			return got.Seq == seq && got.Live
		})
		return ctrl.Snapshot().BreakpointCheck
	}
	got := check(BreakpointOptions{Condition: "f() == 1"})
	require.True(t, got.MayCall)
	require.Empty(t, got.Err)
	require.NoError(t, ctrl.SetBreakpointOptions(activeTab(ctrl), 1, BreakpointOptions{Condition: "f() == 1"}))
	require.Equal(t, "no such symbol", check(BreakpointOptions{Condition: "f() == 1", LogMessage: "{x}"}).Err, "a later error is still found")
}

func sameLine(_ string, line int) int { return line }

// A delete typed in the GDB console removes the editor's breakpoints too, but
// not one that was changed since: GDB is about to get that one.
func TestConsoleDeleteRemovesBreakpoints(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl, backend := startBreakpointSession(t, dbg)
	id := ctrl.Snapshot().ActiveTabID
	file := filepath.Join(backend.lastWorkDir(), "main.s")
	opts := BreakpointOptions{Condition: "$rcx == 2"}
	require.NoError(t, ctrl.SetBreakpointOptions(id, 2, opts))
	require.NoError(t, ctrl.SetBreakpointOptions(id, 3, opts))
	require.NoError(t, ctrl.TraceLine("", id, TraceSpec{DocID: id, Line: 1, Columns: "rax"}))
	ctrl.ToggleBreakpoint(id, 6)
	ctrl.ToggleAddressBreakpoint(0x401000)
	ctrl.ToggleAddressBreakpoint(0x401004)
	var trace debug.Breakpoint
	waitUntil(t, 2*time.Second, "engine receives the breakpoints", func() bool {
		got, _ := dbg.lastBreakpoints()
		i := slices.IndexFunc(got, func(bp debug.Breakpoint) bool { return bp.TraceID != 0 })
		if i >= 0 {
			trace = got[i]
		}
		return len(got) == 4
	})

	dbg.send(debug.Event{
		Kind: debug.EventBreakpointsDeleted,
		Breakpoints: []debug.Breakpoint{
			{File: file, Line: 3, Condition: opts.Condition},
			{File: file, Line: 4}, // as it was before its condition
			trace,
		},
		BreakpointAddrs: []uint64{0x401000},
	})
	waitUntil(t, 2*time.Second, "the breakpoint is gone", func() bool { return !ctrl.HasBreakpoint(id, 2) })
	require.True(t, ctrl.HasBreakpoint(id, 3), "changed since")
	require.True(t, ctrl.HasBreakpoint(id, 6), "not deleted")
	require.NotEmpty(t, ctrl.Snapshot().Trace.Err, "the trace is off")
	ctrl.mu.Lock()
	addrs := maps.Clone(ctrl.addrBPs)
	ctrl.mu.Unlock()
	require.Equal(t, map[uint64]struct{}{0x401004: {}}, addrs)
	want := []debug.Breakpoint{{File: file, Line: 4, Condition: opts.Condition}, {File: file, Line: 7}}
	waitUntil(t, 2*time.Second, "engine keeps the others", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(got, want)
	})
}

// A comment annotation cannot be removed from the text, so it is off for the
// rest of the session.
func TestConsoleDeleteTurnsAnnotationsOff(t *testing.T) {
	dbg := &fakeDebugEngine{available: true}
	ctrl, _ := startBreakpointSession(t, dbg)
	assertBP := debug.Breakpoint{File: "main.s", Line: 1, Condition: "!($rax == 1)"}
	ctrl.mu.Lock()
	ctrl.debugAnn.breakpoints = []debug.Breakpoint{assertBP}
	ctrl.debugAnn.asserts = map[debug.Breakpoint]string{assertBP: "rax == 1"}
	ctrl.mu.Unlock()
	dbg.send(debug.Event{Kind: debug.EventBreakpointsDeleted, Breakpoints: []debug.Breakpoint{assertBP}})
	waitUntil(t, 2*time.Second, "the annotation is off", func() bool {
		ctrl.mu.Lock()
		defer ctrl.mu.Unlock()
		return len(ctrl.debugAnn.breakpoints) == 0 && len(ctrl.debugAnn.asserts) == 0
	})
}

func TestBreakpointMark(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		opts BreakpointOptions
		want BreakpointMark
	}{
		"plain":                {BreakpointOptions{}, PlainBreakpoint},
		"condition":            {BreakpointOptions{Condition: "$rcx == 2"}, BreakpointWithOptions},
		"skip count":           {BreakpointOptions{IgnoreCount: 1}, BreakpointWithOptions},
		"log message":          {BreakpointOptions{LogMessage: "x"}, BreakpointWithOptions},
		"disabled":             {BreakpointOptions{Disabled: true}, DisabledBreakpoint},
		"disabled conditional": {BreakpointOptions{Disabled: true, Condition: "$rcx == 2"}, DisabledBreakpoint},
	} {
		assert.Equal(t, tc.want, tc.opts.Mark(), name)
	}
}
