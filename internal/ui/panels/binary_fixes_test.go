package panels

import (
	"slices"
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mainGraph(t *testing.T) *testShell {
	t.Helper()
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	ts.shell.btnDisasmPlace.Click()
	ts.frame()
	ts.frame()
	require.True(t, ts.shell.disasmFront, "not in the main panel")
	return ts
}

func TestCFGViewCallersFromMainGraph(t *testing.T) {
	ts := mainGraph(t)
	ts.shell.cfg.btnCallers.Click()
	ts.frame()
	ts.frame()
	require.True(t, ts.shell.disasmFront, "disasm front")
	require.Equal(t, viewRefs, ts.shell.binaryView)
	require.True(t, ts.focused(&ts.shell.mainFocus), "main focused")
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
			require.True(t, ts.shell.disasmFront, "disasm front")
			require.True(t, ts.focused(&ts.shell.cfg.tag), "graph focused")
		})
	}
}

func TestGraphViewReleasesGraph(t *testing.T) {
	ts := newTestShell(t, nil)
	openGraph(t, ts, buildCFGBinary(t))
	require.NotNil(t, ts.shell.cfg.shown, "no graph drawn")
	ts.ctrl.CloseBinary()
	ts.frame()
	require.Nil(t, ts.shell.cfg.shown, "the closed listing's graph is still held")
}

func TestNavigationClearsGoToError(t *testing.T) {
	ts := newTestShell(t, nil)
	a := openGraph(t, ts, buildCFGBinary(t))
	ts.shell.gotoErr = "no such symbol"
	a.NavSeq++
	ts.shell.syncStaticListing(a)
	require.Empty(t, ts.shell.gotoErr)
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

	header := labels(&ts.router)
	assert.True(t, slices.ContainsFunc(header, func(l string) bool { return strings.HasSuffix(l, "instructions · partial") }), "header does not say partial: %q", header)
	title := cfgTitle(snap.Analysis)
	assert.True(t, strings.HasSuffix(title, "partial"), "graph title = %q", title)
	var has func(n input.SemanticNode) bool
	has = func(n input.SemanticNode) bool {
		return n.Desc.Label == "Debug Binary" || slices.ContainsFunc(n.Children, has)
	}
	require.Contains(t, labels(&ts.router), "Debug Binary", "no Debug Binary button")
	assert.True(t, slices.ContainsFunc(ts.router.AppendSemantics(nil), func(n input.SemanticNode) bool { return n.Desc.Disabled && has(n) }), "Debug Binary is enabled while the IDE is busy")
}

func TestOverviewCanaryUnknownWithoutSections(t *testing.T) {
	without := overviewLines(&toolchain.ELFInfo{Type: "DYN"})
	assert.Contains(t, without, "Stack canary: unknown", "no sections")
	with := overviewLines(&toolchain.ELFInfo{Type: "DYN", Sections: []toolchain.ELFSection{{Name: ".text"}}})
	assert.Contains(t, with, "Stack canary: off", "with sections")
}
