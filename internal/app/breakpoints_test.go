package app

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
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
			builtPath: "/tmp/asm-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-1/main.s", Line: 3}, {File: "/tmp/asm-ide-1/main.s", Line: 7}},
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
			builtPath: "/tmp/asm-ide-1/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-1/main.s", Line: 3}, {File: "/ws/inc/lib.inc", Line: 2}},
		},
		{
			name:      "unbuilt scratch doc is skipped",
			bps:       map[string]map[int]BreakpointOptions{"scratch:1": lines(5), "scratch:2": lines(1)},
			builtID:   "scratch:2",
			builtPath: "/tmp/asm-ide-2/main.s",
			want:      []debug.Breakpoint{{File: "/tmp/asm-ide-2/main.s", Line: 1}},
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
			got := launchBreakpoints(tt.bps, sameLine, tt.builtID, tt.builtPath, root)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("launchBreakpoints() = %v, want %v", got, tt.want)
			}
			if tt.want == nil && got != nil {
				t.Fatalf("launchBreakpoints() = %#v, want nil", got)
			}
		})
	}
}

func TestDocForFile(t *testing.T) {
	const (
		root      = "/ws"
		builtID   = "main.s"
		builtPath = "/tmp/asm-ide-1/main.s"
	)
	tests := []struct {
		name   string
		file   string
		wantID string
		wantOK bool
	}{
		{"temp path maps to the built ID", "/tmp/asm-ide-1/main.s", "main.s", true},
		{"include under root", "/ws/inc/lib.inc", "inc/lib.inc", true},
		{"unclean include under root", "/ws/inc/../inc/lib.inc", "inc/lib.inc", true},
		{"file outside root", "/usr/lib/x.s", "", false},
		{"root itself", "/ws", "", false},
		{"no source", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := docForFile(tt.file, builtID, builtPath, root)
			if id != tt.wantID || ok != tt.wantOK {
				t.Fatalf("docForFile(%q) = (%q, %v), want (%q, %v)", tt.file, id, ok, tt.wantID, tt.wantOK)
			}
		})
	}
}

func TestLaunchBreakpointsCopiesOptions(t *testing.T) {
	bps := map[string]map[int]BreakpointOptions{"main.s": {
		4: {Disabled: true, Condition: "$rcx == 2", IgnoreCount: 3, LogMessage: "n={$rax}"},
	}}
	got := launchBreakpoints(bps, sameLine, "main.s", "/tmp/x/main.s", "/ws")
	want := []debug.Breakpoint{{File: "/tmp/x/main.s", Line: 4, Disabled: true, Condition: "$rcx == 2", IgnoreCount: 3, LogMessage: "n={$rax}"}}
	if !slices.Equal(got, want) {
		t.Fatalf("launchBreakpoints() = %+v, want %+v", got, want)
	}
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
	if err := ctrl.SetBreakpointOptions(id, 4, opts); err != nil {
		t.Fatalf("SetBreakpointOptions: %v", err)
	}
	want := []debug.Breakpoint{{File: filepath.Join(backend.lastWorkDir(), "main.s"), Line: 5, Condition: "$rcx == 2", IgnoreCount: 1}}
	waitUntil(t, 2*time.Second, "engine receives the options", func() bool {
		got, _ := dbg.lastBreakpoints()
		return slices.Equal(got, want)
	})
	if got, ok := ctrl.BreakpointAt(id, 4); !ok || got != opts {
		t.Fatalf("BreakpointAt = %+v, %v; want %+v", got, ok, opts)
	}
	if got := ctrl.Snapshot().BreakpointOpts[5]; got != opts {
		t.Fatalf("Snapshot().BreakpointOpts[5] = %+v, want %+v", got, opts)
	}
}

func TestSetBreakpointOptionsCreatesBreakpoint(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	if err := ctrl.SetBreakpointOptions(id, 2, BreakpointOptions{Condition: "1"}); err != nil {
		t.Fatalf("SetBreakpointOptions: %v", err)
	}
	if !ctrl.HasBreakpoint(id, 2) {
		t.Fatal("no breakpoint was created on the line")
	}
}

func TestSetBreakpointOptionsRejectsInvalid(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	good := BreakpointOptions{Condition: "$rax == 1"}
	if err := ctrl.SetBreakpointOptions(id, 2, good); err != nil {
		t.Fatalf("SetBreakpointOptions: %v", err)
	}
	if err := ctrl.SetBreakpointOptions(id, 2, BreakpointOptions{LogMessage: "{"}); err == nil {
		t.Fatal("SetBreakpointOptions accepted an unclosed log placeholder")
	}
	if got, _ := ctrl.BreakpointAt(id, 2); got != good {
		t.Fatalf("stored options = %+v after a rejected save, want %+v", got, good)
	}
}

func TestToggleBreakpointEnabled(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID

	ctrl.ToggleBreakpointEnabled(id, 3) // no breakpoint: no-op
	if ctrl.HasBreakpoint(id, 3) {
		t.Fatal("ToggleBreakpointEnabled created a breakpoint")
	}
	opts := BreakpointOptions{Condition: "$rax", IgnoreCount: 2}
	if err := ctrl.SetBreakpointOptions(id, 3, opts); err != nil {
		t.Fatal(err)
	}
	ctrl.ToggleBreakpointEnabled(id, 3)
	if got, _ := ctrl.BreakpointAt(id, 3); !got.Disabled || got.Condition != "$rax" || got.IgnoreCount != 2 {
		t.Fatalf("after disable = %+v", got)
	}
	ctrl.ToggleBreakpointEnabled(id, 3)
	if got, _ := ctrl.BreakpointAt(id, 3); got != opts {
		t.Fatalf("after enable = %+v, want %+v", got, opts)
	}
}

func TestToggleBreakpointDropsOptions(t *testing.T) {
	ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer ctrl.Close()
	id := ctrl.Snapshot().ActiveTabID
	if err := ctrl.SetBreakpointOptions(id, 1, BreakpointOptions{Condition: "$rax"}); err != nil {
		t.Fatal(err)
	}
	ctrl.ToggleBreakpoint(id, 1)
	if ctrl.HasBreakpoint(id, 1) {
		t.Fatal("ToggleBreakpoint did not remove the breakpoint")
	}
	ctrl.ToggleBreakpoint(id, 1)
	if got, ok := ctrl.BreakpointAt(id, 1); !ok || got != (BreakpointOptions{}) {
		t.Fatalf("re-created breakpoint = %+v, %v; want zero options", got, ok)
	}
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
	if got := ctrl.Snapshot().Debug.BreakpointAddrs; !slices.Equal(got, []uint64{0x401004}) {
		t.Fatalf("BreakpointAddrs = %v, want the enabled breakpoint", got)
	}
	ctrl.ToggleBreakpointEnabled(id, 4)
	if got := ctrl.Snapshot().Debug.BreakpointAddrs; len(got) != 0 {
		t.Fatalf("BreakpointAddrs = %v, want none for a disabled breakpoint", got)
	}
}

func TestRenameFileKeepsBreakpointOptions(t *testing.T) {
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{Line: 1})}
	ctrl, _, _ := newBreakpointWorkspace(t, dbg)
	opts := BreakpointOptions{Condition: "$rax == 1", IgnoreCount: 2, LogMessage: "x"}
	if err := ctrl.OpenFile("lib.inc"); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetBreakpointOptions("lib.inc", 1, opts); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.RenameFile("lib.inc", "util.inc"); err != nil {
		t.Fatalf("RenameFile: %v", err)
	}
	if got, ok := ctrl.BreakpointAt("util.inc", 1); !ok || got != opts {
		t.Fatalf("BreakpointAt after rename = %+v, %v; want %+v", got, ok, opts)
	}
}

func TestCheckBreakpointLive(t *testing.T) {
	t.Run("idle", func(t *testing.T) {
		ctrl := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer ctrl.Close()
		seq := ctrl.CheckBreakpointLive(BreakpointOptions{Condition: "$rax == 1"})
		if got := ctrl.Snapshot().BreakpointCheck; got != (BreakpointCheck{Seq: seq}) {
			t.Fatalf("valid draft: %+v, want {Seq:%d}", got, seq)
		}
		seq = ctrl.CheckBreakpointLive(BreakpointOptions{LogMessage: "{"})
		got := ctrl.Snapshot().BreakpointCheck
		if got.Seq != seq || got.Err == "" || got.Live {
			t.Fatalf("invalid draft: %+v, want a static error with Seq %d", got, seq)
		}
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
		if got := ctrl.Snapshot().BreakpointCheck; !strings.Contains(got.Err, "nosuch") {
			t.Fatalf("Err = %q, want the engine's message", got.Err)
		}

		seq = ctrl.CheckBreakpointLive(BreakpointOptions{Condition: "$rcx == 2"})
		waitUntil(t, 2*time.Second, "live check passes", func() bool {
			return ctrl.Snapshot().BreakpointCheck.Seq == seq && ctrl.Snapshot().BreakpointCheck.Live
		})
		if got := ctrl.Snapshot().BreakpointCheck; got.Err != "" {
			t.Fatalf("Err = %q for a valid condition", got.Err)
		}
	})
}

func sameLine(_ string, line int) int { return line }
