package app

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

func TestMergeFolderState(t *testing.T) {
	bp := func(line int, text string) workspace.SavedBreakpoint {
		return workspace.SavedBreakpoint{Line: line, Text: text}
	}
	off := func(line int, text string) workspace.SavedBreakpoint {
		return workspace.SavedBreakpoint{Line: line, Text: text, Disabled: true}
	}
	of := func(bps ...workspace.SavedBreakpoint) workspace.FolderState {
		if len(bps) == 0 {
			return workspace.FolderState{}
		}
		return workspace.FolderState{Breakpoints: map[string][]workspace.SavedBreakpoint{"main.s": bps}}
	}
	for name, tc := range map[string]struct {
		base, mine, theirs, want workspace.FolderState
	}{
		"both added":                {mine: of(bp(3, "c")), theirs: of(bp(1, "a")), want: of(bp(1, "a"), bp(3, "c"))},
		"I removed":                 {base: of(bp(1, "a"), bp(2, "b")), mine: of(bp(2, "b")), theirs: of(bp(1, "a"), bp(2, "b")), want: of(bp(2, "b"))},
		"they removed":              {base: of(bp(1, "a"), bp(2, "b")), mine: of(bp(1, "a"), bp(2, "b")), theirs: of(bp(2, "b")), want: of(bp(2, "b"))},
		"I removed the last":        {base: of(bp(1, "a")), mine: of(), theirs: of(bp(1, "a")), want: of()},
		"they added, I did nothing": {base: of(), mine: of(), theirs: of(bp(1, "a")), want: of(bp(1, "a"))},
		"mine moved":                {base: of(bp(1, "a")), mine: of(bp(4, "a")), theirs: of(bp(1, "a")), want: of(bp(4, "a"))},
		"mine moved onto theirs":    {base: of(bp(1, "a")), mine: of(bp(3, "a")), theirs: of(bp(1, "a"), bp(3, "c")), want: of(bp(3, "a"), bp(3, "c"))},
		"mine moved onto another":   {base: of(bp(1, "a"), bp(3, "c")), mine: of(bp(3, "a"), bp(5, "c")), theirs: of(bp(1, "a"), bp(3, "c")), want: of(bp(3, "a"), bp(5, "c"))},
		"theirs moved":              {base: of(bp(1, "a")), mine: of(bp(1, "a")), theirs: of(bp(4, "a")), want: of(bp(4, "a"))},
		"the line's text changed":   {base: of(bp(1, "a")), mine: of(bp(1, "z")), theirs: of(bp(1, "a")), want: of(bp(1, "z"))},
		"both changed":              {base: of(bp(1, "a")), mine: of(off(1, "a")), theirs: of(bp(1, "z")), want: of(off(1, "a"))},
		"they changed":              {base: of(bp(1, "a")), mine: of(bp(1, "a")), theirs: of(off(1, "a")), want: of(off(1, "a"))},
		"I removed, they changed":   {base: of(bp(1, "a")), mine: of(), theirs: of(off(1, "a")), want: of()},
	} {
		t.Run(name, func(t *testing.T) {
			got := mergeFolderState(tc.base, tc.mine, tc.theirs)
			assert.Equal(t, tc.want.Breakpoints["main.s"], got.Breakpoints["main.s"])
			assert.Len(t, got.Breakpoints, len(tc.want.Breakpoints), "files without breakpoints are left out")
		})
	}
}

func TestMergeFolderStateValues(t *testing.T) {
	of := func(exprs ...string) (s workspace.FolderState) {
		for _, expr := range exprs {
			s.Values = append(s.Values, hexValue(expr))
		}
		return s
	}
	got := mergeFolderState(of("rax", "rbx"), of("rbx", "rcx"), of("rax", "rbx", "rdx"))
	assert.Equal(t, of("rbx", "rcx", "rdx").Values, got.Values)
	got = mergeFolderState(of("rax", "rbx"), of("rax", "rbx"), of("rbx"))
	assert.Equal(t, of("rbx").Values, got.Values, "removed by the other window")

	// Arrays of one address with different lengths are different values.
	var mine, theirs workspace.FolderState
	for i := range MaxValues {
		v := workspace.SavedValue{Expr: "rsi", Type: ValueArray, Count: i + 1, Size: 1}
		mine.Values = append(mine.Values, v)
		v.Size = 8
		theirs.Values = append(theirs.Values, v)
	}
	got = mergeFolderState(of(), mine, theirs)
	assert.Equal(t, mine.Values, got.Values, "this window's values are the ones kept")
	_, dropped := loadValues(got.Values)
	assert.Zero(t, dropped)
}

// twoWindows opens one folder in two controllers, as two IDE windows would.
func twoWindows(t *testing.T) (session, root string, a, b *Controller) {
	t.Helper()
	session = newSessionPath(t)
	root = sourceFolder(t, map[string]string{"main.s": numberedLines(9, "\n")})
	a, b = sessionController(t, session), sessionController(t, session)
	openFolderAndWait(t, a, root)
	openFolderAndWait(t, b, root)
	return session, root, a, b
}

func toggleAndSave(c *Controller, line int) {
	c.ToggleBreakpoint("main.s", line-1)
	c.saveBreakpoints()
}

func TestTwoWindowsKeepEachOthersChanges(t *testing.T) {
	session, root, a, b := twoWindows(t)
	stored := func() []int { return savedLines(t, session, root) }

	toggleAndSave(a, 1)
	toggleAndSave(b, 3)
	assert.Equal(t, []int{1, 3}, stored())
	toggleAndSave(a, 5)
	toggleAndSave(a, 7)
	assert.Equal(t, []int{1, 3, 5, 7}, stored(), "the other window's stays over several saves")
	assert.False(t, a.HasBreakpoint("main.s", 3), "but is not shown")
	toggleAndSave(a, 7)
	toggleAndSave(b, 3)
	assert.Equal(t, []int{1, 5}, stored(), "removals")

	text, _ := a.TabContent("main.s")
	a.UpdateTabContent("main.s", "# new\n"+text)
	require.NoError(t, a.SaveTab("main.s"))
	a.saveBreakpoints()
	assert.Equal(t, []int{2, 6}, stored(), "moved ones leave no copy behind")

	require.NoError(t, a.SetValue(workspace.SavedValue{}, hexValue("rax")))
	a.saveBreakpoints()
	require.NoError(t, b.SetValue(workspace.SavedValue{}, hexValue("rbx")))
	b.saveBreakpoints()
	assert.Equal(t, []workspace.SavedValue{hexValue("rbx"), hexValue("rax")}, savedState(t, session, root).Values)
	a.RemoveValue(hexValue("rax"))
	a.saveBreakpoints()
	assert.Equal(t, []workspace.SavedValue{hexValue("rbx")}, savedState(t, session, root).Values)
}

func TestMovedBreakpointKeepsTheOtherWindowsOnThatLine(t *testing.T) {
	session, root, a, b := twoWindows(t)
	toggleAndSave(a, 1)
	toggleAndSave(b, 3)
	text, _ := a.TabContent("main.s")
	a.UpdateTabContent("main.s", "# one\n# two\n"+text) // a's moves to line 3
	require.NoError(t, a.SaveTab("main.s"))
	a.saveBreakpoints()

	next := sessionController(t, session)
	openFolderAndWait(t, next, root)
	assert.Equal(t, map[string]map[int]BreakpointOptions{"main.s": {3: {}, 5: {}}}, allBreakpoints(next))
}

func TestLastBreakpointRemovedByTheOtherWindowStaysRemoved(t *testing.T) {
	session, root, a, b := twoWindows(t)
	toggleAndSave(a, 1)
	openFolderAndWait(t, b, root) // now both show it
	toggleAndSave(b, 1)
	toggleAndSave(a, 3)
	assert.Equal(t, []int{3}, savedLines(t, session, root))
}

func TestSaveOverAStateFileThatWentBad(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": numberedLines(9, "\n")})
	path := workspace.FolderStatePath(session, root)
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	toggleAndSave(c, 1)

	require.NoError(t, os.WriteFile(path, []byte("{broken"), 0o600))
	toggleAndSave(c, 3)
	assert.Equal(t, []int{1, 3}, savedLines(t, session, root))
	kept, err := os.ReadFile(path + ".unread")
	require.NoError(t, err)
	assert.Equal(t, "{broken", string(kept))

	require.NoError(t, os.Remove(path))
	toggleAndSave(c, 5)
	assert.Equal(t, []int{1, 3, 5}, savedLines(t, session, root))
}

// Reading another folder for a swap that is then given up must not change what
// the open folder's changes are told from.
func TestSaveAfterReadingAnotherFolder(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": numberedLines(9, "\n")})
	other := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	toggleAndSave(c, 1)

	c.readBreakpoints(other, workspace.NewManager())
	toggleAndSave(c, 1)
	assert.Empty(t, savedLines(t, session, root))
}
