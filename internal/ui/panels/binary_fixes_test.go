package panels

import (
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/app"
	"asm-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

func mainGraph(t *testing.T) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	if !ts.shell.disasmFront {
		t.Fatal("not in the main panel")
	}
	return ts
}

func TestCFGViewCallersFromMainGraph(t *testing.T) {
	ts := mainGraph(t)
	ts.shell.cfg.btnCallers.Click()
	ts.frame()
	ts.frame()
	if !ts.shell.disasmFront || ts.shell.binaryView != viewRefs || !ts.focused(&ts.shell.mainFocus) {
		t.Fatalf("front %v, view %d, focused %v", ts.shell.disasmFront, ts.shell.binaryView, ts.focused(&ts.shell.mainFocus))
	}
}

func TestDismissReturnsFocusToMainDisasm(t *testing.T) {
	for name, dismiss := range map[string]func(*testShell){
		"after a dialog": func(ts *testShell) {
			ts.focus(&ts.shell.regFocus)
			ts.shell.focusEditor = true
			ts.frame()
		},
		"palette": func(ts *testShell) {
			ts.shell.palette.Open()
			ts.frame()
			ts.press(key.NameEscape, 0)
		},
		"breakpoint dialog": func(ts *testShell) {
			snap := ts.ctrl.Snapshot()
			ts.shell.bpDialog.Open(snap.ActiveTabID, 0, app.BreakpointOptions{})
			ts.frame()
			ts.press(key.NameEscape, 0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ts := mainGraph(t)
			dismiss(ts)
			ts.frame()
			if !ts.shell.disasmFront || !ts.focused(&ts.shell.cfg.tag) {
				t.Fatalf("front %v, graph focused %v", ts.shell.disasmFront, ts.focused(&ts.shell.cfg.tag))
			}
		})
	}
}

func TestGraphViewReleasesGraph(t *testing.T) {
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	if ts.shell.cfg.shown == nil {
		t.Fatal("no graph drawn")
	}
	ts.ctrl.CloseBinary()
	ts.frame()
	if ts.shell.cfg.shown != nil {
		t.Fatal("the closed listing's graph is still held")
	}
}

func TestNavigationClearsGoToError(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	ts.shell.gotoErr = "no such symbol"
	a.NavSeq++
	ts.shell.syncStaticListing(a)
	if ts.shell.gotoErr != "" {
		t.Fatalf("gotoErr = %q", ts.shell.gotoErr)
	}
}

func TestStaticHeaderPartialAndBusy(t *testing.T) {
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	ts.shell.activeInspectorTab = inspectorTabDisasm
	snap := ts.ctrl.Snapshot()
	snap.Busy = true
	snap.Analysis.Partial = true // a last window: partial, nothing to continue
	ts.shell.binaryView = viewListing
	var ops op.Ops
	ts.shell.layoutStaticDisasm(newTestLayoutContext(&ops, &ts.router, 500, 600), snap)
	ts.router.Frame(&ops)

	if !slices.ContainsFunc(labels(&ts.router), func(l string) bool { return strings.HasSuffix(l, "instructions · partial") }) {
		t.Errorf("header does not say partial: %q", labels(&ts.router))
	}
	if title := cfgTitle(snap.Analysis); !strings.HasSuffix(title, "partial") {
		t.Errorf("graph title = %q", title)
	}
	var has func(n input.SemanticNode) bool
	has = func(n input.SemanticNode) bool {
		return n.Desc.Label == "Debug Binary" || slices.ContainsFunc(n.Children, has)
	}
	if !slices.Contains(labels(&ts.router), "Debug Binary") {
		t.Fatal("no Debug Binary button")
	}
	if !slices.ContainsFunc(ts.router.AppendSemantics(nil), func(n input.SemanticNode) bool { return n.Desc.Disabled && has(n) }) {
		t.Error("Debug Binary is enabled while the IDE is busy")
	}
}

func TestOverviewCanaryUnknownWithoutSections(t *testing.T) {
	without := overviewLines(&toolchain.ELFInfo{Type: "DYN"})
	if !slices.Contains(without, "Stack canary: unknown") {
		t.Errorf("no sections: %q", without)
	}
	with := overviewLines(&toolchain.ELFInfo{Type: "DYN", Sections: []toolchain.ELFSection{{Name: ".text"}}})
	if !slices.Contains(with, "Stack canary: off") {
		t.Errorf("with sections: %q", with)
	}
}
