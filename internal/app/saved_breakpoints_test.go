package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// sourceFolder returns the resolved path of a new folder with files.
func sourceFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	for name, text := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o644))
	}
	return root
}

// sessionController starts the IDE with the session file at session. Closing it
// and starting another is a restart.
func sessionController(t *testing.T, session string) *Controller {
	t.Helper()
	c := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	t.Cleanup(c.Close)
	c.SetSessionPath(session)
	return c
}

// openFolderAndWait waits for the Console lines too, which come after the swap.
func openFolderAndWait(t *testing.T, c *Controller, root string) {
	t.Helper()
	const opened = "[workspace] opened "
	seq, count := c.Snapshot().WorkspaceSeq, strings.Count(logText(c), opened)
	c.OpenFolder(root)
	waitUntil(t, 5*time.Second, "folder open", func() bool {
		s := c.Snapshot()
		return s.WorkspaceSeq != seq && s.WorkspaceRoot == root && strings.Count(strings.Join(s.Logs, "\n"), opened) > count
	})
}

func newSessionPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "session.json")
}

func allBreakpoints(c *Controller) map[string]map[int]BreakpointOptions {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]map[int]BreakpointOptions{}
	for id, set := range c.breakpoints {
		for line, opts := range set {
			if out[id] == nil {
				out[id] = map[int]BreakpointOptions{}
			}
			out[id][line] = opts
		}
	}
	return out
}

func savedState(t *testing.T, session, root string) workspace.FolderState {
	t.Helper()
	state, err := workspace.LoadFolderState(workspace.FolderStatePath(session, root), root)
	require.NoError(t, err)
	return state
}

func TestBreakpointsSurviveRestart(t *testing.T) {
	all := BreakpointOptions{Disabled: true, Condition: "$rcx == 2", IgnoreCount: 3, LogMessage: "rcx={$rcx}"}
	want := map[string]map[int]BreakpointOptions{
		"main.s":      {2: {}, 5: all},
		"src/lib.inc": {2: {Condition: "$rax > 1"}},
		"notes.txt":   {1: {}},
	}
	for name, open := range map[string]func(c *Controller, root string){
		"RestoreSession": func(c *Controller, _ string) { c.RestoreSession() },
		"OpenFolder":     func(c *Controller, root string) { c.OpenFolder(root) },
		"OpenPath":       func(c *Controller, root string) { c.OpenPath(filepath.Join(root, "main.s")) },
	} {
		t.Run(name, func(t *testing.T) {
			session := newSessionPath(t)
			root := sourceFolder(t, map[string]string{
				"main.s":      numberedLines(9, "\n"),
				"src/lib.inc": "f:\n    ret\n",
				"notes.txt":   "one\ntwo\n",
			})
			c := sessionController(t, session)
			openFolderAndWait(t, c, root)
			for id, set := range want {
				require.NoError(t, c.OpenFile(id))
				for line, opts := range set {
					require.NoError(t, c.SetBreakpointOptions(id, line-1, opts))
				}
			}
			require.True(t, c.CloseTab("src/lib.inc"))
			require.True(t, c.CloseTab("notes.txt"))
			c.Close()

			next := sessionController(t, session)
			open(next, root)
			waitUntil(t, 5*time.Second, "folder open", func() bool {
				return next.Snapshot().WorkspaceRoot == root && strings.Contains(logText(next), "ed "+filepath.Base(root)) // opened or restored
			})
			assert.Equal(t, want, allBreakpoints(next))
			assert.NotContains(t, logText(next), "dropped")
			// A file that another program changes before its tab opens is followed.
			require.NoError(t, os.WriteFile(filepath.Join(root, "src/lib.inc"), []byte("# new\nf:\n    ret\n"), 0o644))
			require.NoError(t, next.OpenFile("src/lib.inc"))
			assert.True(t, next.HasBreakpoint("src/lib.inc", 2))

			entries, err := os.ReadDir(root)
			require.NoError(t, err)
			assert.Len(t, entries, 3, "nothing is written to the folder")
		})
	}
}

func TestRestoreLeavesTheFileAlone(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\nret\n"})
	path := workspace.FolderStatePath(session, root)
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.Close()
	assert.NoDirExists(t, filepath.Dir(path), "a folder without breakpoints gets no file")

	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.ToggleBreakpoint("main.s", 1)
	c.Close()
	before, err := os.Stat(path)
	require.NoError(t, err)
	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	require.True(t, c.CloseTab("main.s"))
	require.NoError(t, c.OpenFile("main.s"))
	c.Close()
	after, err := os.Stat(path)
	require.NoError(t, err)
	assert.True(t, os.SameFile(before, after), "it was written again without a change")
}

func TestPlaceBreakpoints(t *testing.T) {
	bp := func(line int, text string) workspace.SavedBreakpoint {
		return workspace.SavedBreakpoint{Line: line, Text: text}
	}
	const text = "a\nret\nb\nret\n\tc # caf\xe9\r\nd"
	for name, tc := range map[string]struct {
		saved         []workspace.SavedBreakpoint
		placed        []int
		lost, invalid []int
	}{
		"same line":                  {saved: []workspace.SavedBreakpoint{bp(3, "b")}, placed: []int{3}},
		"same line, text twice":      {saved: []workspace.SavedBreakpoint{bp(4, "ret")}, placed: []int{4}},
		"moved":                      {saved: []workspace.SavedBreakpoint{bp(1, "b")}, placed: []int{3}},
		"moved from beyond the end":  {saved: []workspace.SavedBreakpoint{bp(99, "d")}, placed: []int{6}},
		"moved, text twice":          {saved: []workspace.SavedBreakpoint{bp(3, "ret")}, lost: []int{3}},
		"gone":                       {saved: []workspace.SavedBreakpoint{bp(1, "A")}, lost: []int{1}},
		"line endings and encodings": {saved: []workspace.SavedBreakpoint{bp(5, "\tc # caf\uFFFD")}, placed: []int{5}},
		"the exact line wins":        {saved: []workspace.SavedBreakpoint{bp(1, "b"), bp(3, "b")}, placed: []int{3}, lost: []int{1}},
		"twice":                      {saved: []workspace.SavedBreakpoint{bp(3, "b"), bp(3, "b")}, placed: []int{3}, lost: []int{3}},
		"line numbers out of range":  {saved: []workspace.SavedBreakpoint{bp(0, "x"), bp(-1<<63, "y"), bp(1<<62, "z")}, lost: []int{0, -1 << 63, 1 << 62}},
		"options": {
			saved: []workspace.SavedBreakpoint{
				{Line: 1, Text: "a", Condition: "$rax = 1"},
				{Line: 2, Text: "ret", LogMessage: strings.Repeat("x", 5000)},
				{Line: 3, Text: "b", IgnoreCount: -1},
				{Line: 4, Text: "ret", Condition: "1\n-exec-run"},
			},
			invalid: []int{1, 2, 3, 4},
		},
	} {
		t.Run(name, func(t *testing.T) {
			placed, lost, invalid := placeBreakpoints(tc.saved, text)
			assert.Len(t, placed, len(tc.placed))
			for _, line := range tc.placed {
				assert.Contains(t, placed, line)
			}
			assert.Equal(t, tc.lost, lost)
			assert.Equal(t, tc.invalid, invalid)
		})
	}
}

// The editor's text can differ from the file at the next start.
func TestSavedBreakpointsOfUnsavedText(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": numberedLines(4, "\n") + "    ret\n    ret\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.ToggleBreakpoint("main.s", 2) // mov eax, 3
	c.ToggleBreakpoint("main.s", 4) // the first ret
	text, _ := c.TabContent("main.s")
	c.UpdateTabContent("main.s", "# one\n# two\n# three\n"+text)
	c.ToggleBreakpoint("main.s", 0) // a line that is not in the file
	require.True(t, c.HasBreakpoint("main.s", 5))
	c.Close()

	next := sessionController(t, session)
	openFolderAndWait(t, next, root)
	assert.Equal(t, map[string]map[int]BreakpointOptions{"main.s": {3: {}}}, allBreakpoints(next))
	assert.Contains(t, logText(next), "main.s: dropped breakpoints at line 1, 8:")
}

// An edit that keeps the number of lines does not touch the breakpoints, but the
// saved text has to follow it.
func TestSavedBreakpointFollowsEditOfItsLine(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\nret\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.ToggleBreakpoint("main.s", 1)
	openFolderAndWait(t, c, root) // saves it
	c.UpdateTabContent("main.s", "nop\nleave\n")
	require.NoError(t, c.SaveTab("main.s"))
	c.Close()
	assert.Equal(t, []workspace.SavedBreakpoint{{Line: 2, Text: "leave"}}, savedState(t, session, root).Breakpoints["main.s"])
}

func TestSavedBreakpointsAreWrittenSoon(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": numberedLines(5, "\n")})
	synctest.Test(t, func(t *testing.T) {
		c := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
		defer c.Close()
		c.SetSessionPath(session)
		c.OpenFolder(root)
		synctest.Wait()
		for c.Snapshot().WorkspaceRoot != root {
			time.Sleep(time.Millisecond)
		}
		c.ToggleBreakpoint("main.s", 0)
		c.ToggleBreakpoint("main.s", 2)
		time.Sleep(2 * breakpointSaveDelay)
		synctest.Wait()
		waitUntil(t, time.Minute, "saved without Close", func() bool { return len(savedState(t, session, root).Breakpoints["main.s"]) == 2 })
		c.ToggleBreakpoint("main.s", 0)
		c.ToggleBreakpoint("main.s", 2)
		waitUntil(t, time.Minute, "clearing them saved without Close", func() bool { return len(savedState(t, session, root).Breakpoints) == 0 })
	})
}

func TestSavedBreakpointsFollowEntries(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"src/main.s": "nop\nret\n", "src/lib.s": "f:\nret\n", "old.s": "g:\nret\n", "gone.s": "h:\n"})
	c := sessionController(t, session)
	c.trash = func(_ context.Context, path string) error { return os.RemoveAll(path) }
	openFolderAndWait(t, c, root)
	for _, id := range []string{"src/main.s", "src/lib.s", "old.s", "gone.s"} {
		require.NoError(t, c.OpenFile(id))
		c.ToggleBreakpoint(id, 0)
	}
	require.True(t, c.CloseTab("src/lib.s"))
	openFolderAndWait(t, c, root) // saves them, and closes the tabs
	require.NoError(t, c.RenameEntry(root, "src", "code"))
	require.NoError(t, c.RenameFile("old.s", "new.s"))
	require.NoError(t, c.DeleteEntry(root, "gone.s", false))
	c.Close()

	want := map[string]map[int]BreakpointOptions{"code/main.s": {1: {}}, "code/lib.s": {1: {}}, "new.s": {1: {}}}
	next := sessionController(t, session)
	openFolderAndWait(t, next, root)
	assert.Equal(t, want, allBreakpoints(next))
	assert.NotContains(t, logText(next), "dropped")
}

func TestScratchBreakpointsAreSavedOnceItIsAFile(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	doc := c.NewScratchTab("")
	c.UpdateTabContent(doc.ID, "one:\ntwo:\n")
	c.ToggleBreakpoint(doc.ID, 1)
	c.saveBreakpoints()
	assert.Empty(t, savedState(t, session, root).Breakpoints)
	require.NoError(t, c.SaveAs(doc.ID, "new.s"))
	c.Close()
	assert.Equal(t, map[string][]workspace.SavedBreakpoint{"new.s": {{Line: 2, Text: "two:"}}}, savedState(t, session, root).Breakpoints)
}

// A debug start forgets the texts of closed files.
func TestSavedBreakpointOfClosedFileAfterDebugStart(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\n", "lib.s": "f:\nret\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	require.NoError(t, c.OpenFile("lib.s"))
	c.ToggleBreakpoint("lib.s", 1)
	require.True(t, c.CloseTab("lib.s"))
	c.mu.Lock()
	clear(c.closedTexts)
	c.mu.Unlock()
	c.Close()
	assert.Equal(t, []workspace.SavedBreakpoint{{Line: 2, Text: "ret"}}, savedState(t, session, root).Breakpoints["lib.s"])
}

func TestSavedBreakpointOfFileNameThatIsNotUTF8(t *testing.T) {
	const name = "caf\xe9.s"
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\n", name: "f:\nret\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	require.NoError(t, c.OpenFile(name))
	c.ToggleBreakpoint(name, 1)
	want := allBreakpoints(c)
	require.Len(t, want[name], 1)
	c.Close()

	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	assert.Equal(t, want, allBreakpoints(c))
	assert.NotContains(t, logText(c), "dropped")
}

func TestBadBreakpointFileOpensTheFolder(t *testing.T) {
	outside := sourceFolder(t, map[string]string{"secret.s": "nop\n"})
	for name, tc := range map[string]struct {
		body string
		log  string
	}{
		"malformed":    {`{"folder"`, "saved breakpoints"},
		"oversized":    {strings.Repeat(" ", 1<<20+1), "saved breakpoints"},
		"other folder": {`{"folder": "/elsewhere", "breakpoints": {"main.s": [{"line": 1, "text": "nop"}]}}`, "saved breakpoints"},
		"bad paths": {`{"folder": "ROOT", "breakpoints": {
			"../secret.s": [{"line": 1, "text": "nop"}],
			"OUTSIDE/secret.s": [{"line": 1, "text": "nop"}],
			"link.s": [{"line": 1, "text": "nop"}],
			"./main.s": [{"line": 1, "text": "nop"}],
			"scratch:1": [{"line": 1, "text": "nop"}],
			"": [{"line": 1, "text": "nop"}],
			"gone.s": [{"line": 1, "text": "nop"}]
		}}`, "gone.s"},
	} {
		t.Run(name, func(t *testing.T) {
			session := newSessionPath(t)
			root := sourceFolder(t, map[string]string{"main.s": "nop\n"})
			require.NoError(t, os.Symlink(filepath.Join(outside, "secret.s"), filepath.Join(root, "link.s")))
			path := workspace.FolderStatePath(session, root)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			body := strings.NewReplacer("ROOT", root, "OUTSIDE", outside).Replace(tc.body)
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			c := sessionController(t, session)
			openFolderAndWait(t, c, root)
			assert.Contains(t, logText(c), tc.log)
			assert.Empty(t, allBreakpoints(c))
			c.ToggleBreakpoint("main.s", 0)
			c.Close()
			assert.Len(t, savedState(t, session, root).Breakpoints, 1)
			if name == "bad paths" { // it could be read
				assert.NoFileExists(t, path+".unread")
				return
			}
			kept, err := os.ReadFile(path + ".unread")
			require.NoError(t, err)
			assert.True(t, body == string(kept), "the file that could not be read is kept")
		})
	}
}

func TestNoBreakpointFileWithoutSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	c := NewController(config.DefaultConfig(), "", "", nil, nil, nil)
	defer c.Close()
	openFolderAndWait(t, c, root)
	c.ToggleBreakpoint("main.s", 0)
	c.Close()
	entries, err := os.ReadDir(os.Getenv("XDG_CONFIG_HOME"))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

// Changes made right before a switch, and while one runs, stay with their folder.
func TestSavedBreakpointsSwitchingFolders(t *testing.T) {
	session := newSessionPath(t)
	a := sourceFolder(t, map[string]string{"main.s": numberedLines(20, "\n")})
	b := sourceFolder(t, map[string]string{"main.s": strings.ReplaceAll(numberedLines(20, "\n"), "eax", "ebx")})
	c := sessionController(t, session)
	openFolderAndWait(t, c, a)
	for i := range 10 {
		c.ToggleBreakpoint("main.s", i)
		openFolderAndWait(t, c, []string{b, a, a}[i%3])
	}
	// i = 0, 2, 3, 5, 6, 8, 9 were set with a open, and 1, 4, 7 with b open.
	c.CloseFolder()
	assert.Empty(t, allBreakpoints(c))
	lines := func(root string) (lines []int) {
		for _, bp := range savedState(t, session, root).Breakpoints["main.s"] {
			lines = append(lines, bp.Line)
		}
		return lines
	}
	assert.Equal(t, []int{1, 3, 4, 6, 7, 9, 10}, lines(a))
	assert.Equal(t, []int{2, 5, 8}, lines(b))
}

func TestSavedBreakpointsChangedDuringSwitches(t *testing.T) {
	session := newSessionPath(t)
	const n = 200
	roots := make([]string, 3)
	for i := range roots {
		roots[i] = sourceFolder(t, map[string]string{"main.s": strings.ReplaceAll(numberedLines(n, "\n"), "eax", fmt.Sprintf("r%dd", i+8))})
	}
	c := sessionController(t, session)
	openFolderAndWait(t, c, roots[0])

	// Every toggle goes to a line of its own, so none may be missing or in two files.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	toggled := 0
	wg.Go(func() {
		for ; toggled < n; toggled++ {
			select {
			case <-stop:
				return
			default:
			}
			c.ToggleBreakpoint("main.s", toggled)
			time.Sleep(200 * time.Microsecond)
		}
	})
	for i := range 12 {
		openFolderAndWait(t, c, roots[(i+i/3)%3])
	}
	close(stop)
	wg.Wait()
	c.Close()

	seen := map[int]string{}
	for i, root := range roots {
		for _, bp := range savedState(t, session, root).Breakpoints["main.s"] {
			assert.Empty(t, seen[bp.Line], "line %d is in two files", bp.Line)
			seen[bp.Line] = root
			assert.Equal(t, fmt.Sprintf("    mov r%dd, %d", i+8, bp.Line), bp.Text)
		}
	}
	assert.Len(t, seen, toggled)
	assert.NotContains(t, logText(c), "dropped")
}

// A breakpoint_at objective passes as soon as the breakpoint is there, so one
// restored after a reset would pass it for the learner.
func TestLessonBreakpointsAreNotSaved(t *testing.T) {
	dir := t.TempDir()
	session := filepath.Join(dir, "session.json")
	lessons, progress := filepath.Join(dir, "lessons"), filepath.Join(dir, "p.json")
	ctrl, _ := newTutorialController(t, lessons, progress, 55, &fakeDebugEngine{available: true})
	ctrl.SetSessionPath(session)
	root := startLessonAndWait(t, ctrl, "first-steps", "loops-debugging", "gas").WorkspaceRoot
	ctrl.LessonGoto(1)
	ctrl.ToggleBreakpoint("main.s", 11)
	o, _ := objectiveByID(ctrl.Snapshot().Tutorial.Active, "set-loop")
	require.True(t, o.Passed)
	seq := ctrl.Snapshot().WorkspaceSeq
	ctrl.LessonReset()
	waitUntil(t, 5*time.Second, "lesson reset", func() bool { return ctrl.Snapshot().WorkspaceSeq != seq })
	ctrl.LessonGoto(1)
	o, ok := objectiveByID(ctrl.Snapshot().Tutorial.Active, "set-loop")
	require.True(t, ok)
	assert.False(t, o.Passed, "the learner has not set it again")
	ctrl.ToggleBreakpoint("main.s", 11)
	ctrl.Close()
	path := workspace.FolderStatePath(session, root)
	assert.NoFileExists(t, path)

	// Not even from a file that is there, whether or not the lessons are loaded.
	require.NoError(t, os.Remove(progress))
	require.NoError(t, workspace.SaveFolderState(path, workspace.FolderState{Folder: root, Breakpoints: map[string][]workspace.SavedBreakpoint{
		"main.s": {{Line: 12, Text: strings.Split(ctrl.Snapshot().ActiveContent, "\n")[11]}},
	}}))
	next := sessionController(t, session)
	next.mu.Lock()
	next.lessonsDir = lessons // as SetTutorialPaths does before it loads them
	next.mu.Unlock()
	next.RestoreSession()
	waitUntil(t, 5*time.Second, "folder open", func() bool { return next.Snapshot().WorkspaceRoot == root })
	next.SetTutorialPaths(lessons, progress)
	waitUntil(t, 10*time.Second, "lesson attached", func() bool {
		s := next.Snapshot()
		return s.Tutorial != nil && s.Tutorial.Active != nil
	})
	next.LessonGoto(1)
	o, ok = objectiveByID(next.Snapshot().Tutorial.Active, "set-loop")
	require.True(t, ok)
	assert.False(t, o.Passed)
	assert.Empty(t, allBreakpoints(next))
}

// What another window wrote is what the folder is opened with, and what a change
// is compared with.
func TestSavedBreakpointsWrittenByAnotherWindow(t *testing.T) {
	session := newSessionPath(t)
	a := sourceFolder(t, map[string]string{"main.s": numberedLines(5, "\n")})
	b := sourceFolder(t, map[string]string{"main.s": "nop\n"})
	c := sessionController(t, session)
	openFolderAndWait(t, c, a)
	c.ToggleBreakpoint("main.s", 0)
	openFolderAndWait(t, c, b)
	mine := savedState(t, session, a)

	other := sessionController(t, session)
	openFolderAndWait(t, other, a)
	other.ToggleBreakpoint("main.s", 3)
	other.Close()

	openFolderAndWait(t, c, a)
	require.Equal(t, map[string]map[int]BreakpointOptions{"main.s": {1: {}, 4: {}}}, allBreakpoints(c))
	c.ToggleBreakpoint("main.s", 3) // as this window had saved it before
	c.Close()
	assert.Equal(t, mine, savedState(t, session, a))
}

func TestDroppedBreakpointReturnsWithItsLine(t *testing.T) {
	session := newSessionPath(t)
	root := sourceFolder(t, map[string]string{"main.s": "nop\nret\n"})
	path := filepath.Join(root, "main.s")
	c := sessionController(t, session)
	openFolderAndWait(t, c, root)
	c.ToggleBreakpoint("main.s", 1)
	c.Close()

	require.NoError(t, os.WriteFile(path, []byte("nop\n"), 0o644))
	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	assert.Contains(t, logText(c), "main.s: dropped breakpoints at line 2:")
	assert.Empty(t, allBreakpoints(c))
	c.Close()

	require.NoError(t, os.WriteFile(path, []byte("nop\nret\n"), 0o644))
	c = sessionController(t, session)
	openFolderAndWait(t, c, root)
	assert.Equal(t, map[string]map[int]BreakpointOptions{"main.s": {2: {}}}, allBreakpoints(c))
}
