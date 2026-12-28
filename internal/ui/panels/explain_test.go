package panels

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const explainAnswer = "`mov` copies a value."

// explainShell returns a shell with AI on, a local server that answers with
// explainAnswer, and the number of requests that server got.
func explainShell(t *testing.T) (*testShell, *atomic.Int64) {
	t.Helper()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, err := fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, explainAnswer)
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	ts := newTestShell(t, func(c *config.Config) {
		c.AI.Enabled = true
		c.AI.BaseURL = srv.URL
		c.AI.Model = "test-model"
	})
	return ts, &requests
}

// explainOpen shows the preview for the first line of the loaded tab.
func explainOpen(t *testing.T, ts *testShell) {
	t.Helper()
	ts.shell.paletteChosen = app.CmdExplain
	ts.frame()
	ts.frame()
	snap := ts.ctrl.Snapshot()
	require.NotNil(t, snap.Explain, snap.StatusText)
	require.Equal(t, app.ExplainPreview, snap.Explain.Phase)
}

// explainFrames draws the dialog alone, in a window of the given size.
type explainFrames struct {
	router input.Router
	ops    op.Ops
	dialog *ExplainDialog
	th     *uitheme.ResolvedTheme
	ctrl   *app.Controller
	size   image.Point
}

func newExplainFrames(t *testing.T, theme string, scale float32, size image.Point) *explainFrames {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Theme = theme
	cfg.Accessibility.UIScale = scale
	ctrl := app.NewController(cfg, "", "", nil, nil, nil)
	t.Cleanup(ctrl.Close)
	shell := NewShell(ctrl, uitheme.NewFontRegistry())
	t.Cleanup(shell.Close)
	return &explainFrames{dialog: NewExplainDialog(), th: shell.th, ctrl: ctrl, size: size}
}

func (f *explainFrames) frame(st *app.ExplainState) (layout.Dimensions, string) {
	f.ops.Reset()
	gtx := newTestLayoutContext(&f.ops, &f.router, f.size.X, f.size.Y)
	gtx.Metric = uitheme.ScaleMetric(gtx.Metric, f.th.UIScale)
	dims, copied := f.dialog.Layout(gtx, f.th, f.ctrl, st)
	f.router.Frame(&f.ops)
	return dims, copied
}

// button returns where the button with this label was drawn.
func (f *explainFrames) button(label string) image.Rectangle {
	nodes := map[input.SemanticID]input.SemanticNode{}
	var n input.SemanticNode
	for _, node := range f.router.AppendSemantics(nil) {
		nodes[node.ID] = node
		if node.Desc.Label == label {
			n = node
		}
	}
	for n.ID != 0 && n.Desc.Gestures&input.ClickGesture == 0 {
		n = nodes[n.ParentID]
	}
	return n.Desc.Bounds
}

func TestExplainCommandRefusedWhenOff(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.paletteChosen = app.CmdExplain
	ts.frame()
	snap := ts.ctrl.Snapshot()
	assert.Nil(t, snap.Explain)
	assert.Contains(t, snap.StatusText, "Settings")
}

func TestExplainDialogBlocksCommandsAndEscapeCloses(t *testing.T) {
	ts, requests := explainShell(t)
	explainOpen(t, ts)

	ts.press(key.NameF5, 0)
	ts.frame()
	assert.Equal(t, app.DebugIdle, ts.ctrl.Snapshot().DebugState)
	assert.Zero(t, ts.dbg.starts.Load())
	require.NotNil(t, ts.ctrl.Snapshot().Explain)

	ts.press(key.NameEscape, 0)
	ts.frame()
	ts.frame()
	assert.Nil(t, ts.ctrl.Snapshot().Explain)
	assert.True(t, ts.focused(ts.shell.panelTag(panelEditor)), "focus did not return to the editor")
	assert.Zero(t, requests.Load())
}

func TestExplainDialogCancelReturnsToEditor(t *testing.T) {
	ts, requests := explainShell(t)
	explainOpen(t, ts)
	ts.clickLabel("Cancel", 0)
	ts.frame()
	ts.frame()
	assert.Nil(t, ts.ctrl.Snapshot().Explain)
	assert.True(t, ts.focused(ts.shell.panelTag(panelEditor)), "focus did not return to the editor")
	assert.Zero(t, requests.Load())
}

func TestExplainDialogEnterSendsToLocalHost(t *testing.T) {
	ts, requests := explainShell(t)
	explainOpen(t, ts)
	ts.frame()
	require.True(t, ts.focused(&ts.shell.explain.btnSend))
	assert.Zero(t, requests.Load(), "the preview sent a request")

	ts.press(key.NameReturn, 0)
	ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	ts.frame()
	waitUntilTrue(t, "answer", func() bool {
		st := ts.ctrl.Snapshot().Explain
		return st != nil && st.Phase == app.ExplainDone
	})
	assert.EqualValues(t, 1, requests.Load())

	ts.frame()
	ts.frame()
	assert.True(t, ts.focused(&ts.shell.explain.btnCancel), "Close is not focused")
	ts.clickLabel("Copy", 0)
	ts.frame()
	_, copied, ok := ts.router.WriteClipboard()
	require.True(t, ok, "Copy wrote nothing")
	assert.Equal(t, explainAnswer, string(copied))
}

func TestExplainDialogDefaultFocus(t *testing.T) {
	local := app.ExplainState{Phase: app.ExplainPreview, Dest: "localhost:11434", Local: true, Model: "m"}
	for _, phase := range []app.ExplainPhase{app.ExplainPreview, app.ExplainWaiting, app.ExplainDone, app.ExplainFailed} {
		f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
		st := local
		st.Phase = phase
		f.frame(&st)
		f.frame(&st)
		want := &f.dialog.btnCancel
		if phase == app.ExplainPreview || phase == app.ExplainFailed {
			want = &f.dialog.btnSend
		}
		assert.True(t, f.router.Source().Focused(want), "phase %d", phase)
	}
}

func TestExplainDialogDefaultsToCancelForRemoteHost(t *testing.T) {
	for _, st := range []*app.ExplainState{
		{Phase: app.ExplainPreview, Dest: "api.example.com", Model: "m"},
		{Phase: app.ExplainPreview, Dest: "Codex", Note: "Codex may read other files on this machine."},
	} {
		f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
		f.frame(st)
		f.frame(st)
		assert.True(t, f.router.Source().Focused(&f.dialog.btnCancel), st.Dest)
		assert.False(t, f.router.Source().Focused(&f.dialog.btnSend), st.Dest)
	}
}

func TestExplainRowsNameDestination(t *testing.T) {
	for want, st := range map[string]app.ExplainState{
		"Sends the text below to localhost:1 on this machine (model m).":             {Dest: "localhost:1", Local: true, Model: "m"},
		"Sends the text below to api.example.com. It leaves this machine. (model m)": {Dest: "api.example.com", Model: "m"},
		"Sends the text below to Codex. It leaves this machine. A note.":             {Dest: "Codex", Note: "A note."},
	} {
		rows := explainRows(&st)
		require.NotEmpty(t, rows)
		assert.Equal(t, want, rows[0].text)
		assert.Equal(t, !st.Local, rows[0].tone == explainWarning, want)
	}
}

func TestExplainRowsShowWholePrompt(t *testing.T) {
	rows := explainRows(&app.ExplainState{Phase: app.ExplainPreview, Prompt: "first\n\n\tlast"})
	var all []string
	for _, r := range rows[1:] {
		all = append(all, r.text)
	}
	assert.Equal(t, "Instructions:\n"+ai.SystemPrompt+"\nPrompt:\nfirst\n\n    last", strings.Join(all, "\n"))
}

func explainPhases() map[string]*app.ExplainState {
	remote := app.ExplainState{Dest: "api.example.com", Model: "some-model"}
	with := func(edit func(*app.ExplainState)) *app.ExplainState {
		st := remote
		edit(&st)
		return &st
	}
	return map[string]*app.ExplainState{
		"preview": with(func(st *app.ExplainState) {
			st.Phase = app.ExplainPreview
			st.Prompt = "Assembler: GAS\n\n\tmov $1, %rax\n\nState:\n{" + strings.Repeat(`"rax":"0x0000000000000001",`, 150) + "}"
		}),
		"waiting": with(func(st *app.ExplainState) { st.Phase = app.ExplainWaiting }),
		"done": with(func(st *app.ExplainState) {
			st.Phase = app.ExplainDone
			st.Unverified = []string{"movzz", "addqq"}
			st.Answer = strings.Repeat("`mov` copies the value 1 into the register rax.\n", 400)
		}),
		"failed": with(func(st *app.ExplainState) {
			st.Phase = app.ExplainFailed
			st.Err = "api.example.com: " + strings.Repeat("x", 500)
		}),
	}
}

func TestExplainDialogLayoutAllPhases(t *testing.T) {
	buttons := map[string][]string{
		"preview": {"Cancel", "Send"}, "waiting": {"Cancel"}, "done": {"Copy", "Close"}, "failed": {"Close", "Retry"},
	}
	window := image.Rect(0, 0, 860, 540)
	for _, theme := range config.ListThemes("") {
		f := newExplainFrames(t, theme, 2.5, window.Max)
		for name, st := range explainPhases() {
			t.Run(theme+"/"+name, func(t *testing.T) {
				var dims layout.Dimensions
				for range 3 {
					dims, _ = f.frame(st)
				}
				assert.LessOrEqual(t, dims.Size.Y, window.Dy())
				assert.Positive(t, f.dialog.viewH, "no room for the text")
				for _, label := range buttons[name] {
					b := f.button(label)
					require.False(t, b.Empty(), "no button %q", label)
					assert.True(t, b.In(window), "%q at %v", label, b)
				}
			})
		}
	}
}

func TestExplainDialogScrollsByKeyboard(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
	press := func(st *app.ExplainState, name key.Name) {
		f.router.Queue(key.Event{Name: name, State: key.Press})
		f.frame(st)
		f.frame(st)
	}
	st := &app.ExplainState{Phase: app.ExplainPreview, Dest: "localhost:1", Local: true, Prompt: strings.Repeat("nop\n", 400)}
	f.frame(st)
	f.frame(st)
	pos := func() layout.Position { return f.dialog.list.Position }
	require.Zero(t, pos().First)
	press(st, key.NamePageDown)
	page := pos().First
	assert.Positive(t, page)
	press(st, key.NameDownArrow)
	assert.Greater(t, pos().First, page)
	press(st, key.NameUpArrow)
	press(st, key.NamePageUp)
	assert.Zero(t, pos().First)
	assert.True(t, f.router.Source().Focused(&f.dialog.btnSend), "scrolling moved the focus")
}

// One line of debugger state can be many screens tall. Paging must not skip any
// of it, and must reach its end.
func TestExplainDialogPagesThroughOneLongLine(t *testing.T) {
	f := newExplainFrames(t, "", 2.5, image.Pt(860, 540))
	st := explainPhases()["preview"]
	f.frame(st)
	f.frame(st)
	last := len(f.dialog.rows) - 1
	atEnd := func() bool {
		p := f.dialog.list.Position
		return p.First+p.Count == last+1 && p.OffsetLast >= 0
	}
	pages := 0
	for ; !atEnd() && pages < 500; pages++ {
		before := f.dialog.list.Position
		f.router.Queue(key.Event{Name: key.NamePageDown, State: key.Press})
		f.frame(st)
		after := f.dialog.list.Position
		if before.First == after.First {
			assert.LessOrEqual(t, after.Offset-before.Offset, f.dialog.viewH, "a page skipped text")
		}
	}
	assert.True(t, atEnd(), "the end was not reached")
	assert.Greater(t, pages, 5)
}
