package panels

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"asm-ide/internal/debug"
)

// lineInView reports whether the 1-based line is fully inside the editor.
func lineInView(ts *testShell, line1 int) bool {
	_, pos := ts.shell.editor.ConvertPos(line1-1, 0)
	return pos.Y > 0 && int(pos.Y) < ts.shell.editor.TextView().Viewport().Dy()
}

func TestEditorFollowsPausedLine(t *testing.T) {
	ts := newTestShell(t, nil)
	src := strings.Repeat("nop\n", 200)
	file := filepath.Join(t.TempDir(), "main.s")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ts.ctrl.OpenPath(file)
	waitUntilTrue(t, "file open", func() bool { ts.frame(); return ts.ctrl.Snapshot().ActiveTabID == "main.s" })
	ed := ts.shell.editor
	stop := func(line int, rip uint64) {
		t.Helper()
		ts.dbg.mu.Lock()
		ch := ts.dbg.events
		ts.dbg.mu.Unlock()
		ch <- debug.Event{Kind: debug.EventStopped, Snapshot: debug.Snapshot{File: file, Line: line, RIP: rip}}
		waitUntilTrue(t, "stop delivered", func() bool { ts.frame(); return ts.ctrl.Snapshot().Debug.RIP == rip })
		ts.frame()
	}

	startStoppedWithRichSnap(t, ts, debug.Snapshot{File: file, Line: 1, RIP: 0x401000})
	ts.focus(&ts.shell.consoleInput)
	caret, _ := ed.Selection()

	stop(150, 0x401010)
	if got := ts.ctrl.Snapshot().ActiveLine; got != 150 {
		t.Fatalf("ActiveLine = %d, want 150", got)
	}
	if !lineInView(ts, 150) {
		t.Fatal("the program paused at line 150 but the editor does not show it")
	}
	if got, _ := ed.Selection(); got != caret {
		t.Errorf("the caret moved from %d to %d", caret, got)
	}
	if !ts.router.Source().Focused(&ts.shell.consoleInput) {
		t.Error("a stop took the focus from the program input row")
	}

	// A stop on a line already in view must not move the text.
	before := ed.TextView().ScrollOff()
	stop(151, 0x401011)
	if got := ed.TextView().ScrollOff(); got != before {
		t.Errorf("stepping to a visible line scrolled from %v to %v", before, got)
	}

	// Reading elsewhere while paused is left alone until the next stop,
	// even one on the same line.
	ed.TextView().ScrollRel(0, -1<<20)
	ts.frame()
	ts.frame()
	if y := ed.TextView().ScrollOff().Y; y != 0 {
		t.Errorf("the editor scrolled back to %d without a new stop", y)
	}
	stop(151, 0x401012)
	if !lineInView(ts, 151) {
		t.Error("a new stop on the same line did not bring it back into view")
	}
}
