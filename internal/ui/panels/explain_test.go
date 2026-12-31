package panels

import (
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const explainAnswer = "`mov` copies a value."

// explainServer is a local model that answers with explainAnswer.
type explainServer struct {
	requests atomic.Int64
	failing  atomic.Bool   // answer with an error instead
	hold     chan struct{} // when not nil, each answer waits for a value or the close
}

// explainShell returns a shell with AI on and the server it asks. With held set,
// the server answers only once its hold channel lets it.
func explainShell(t *testing.T, held bool) (*testShell, *explainServer) {
	t.Helper()
	es := &explainServer{}
	if held {
		es.hold = make(chan struct{})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		es.requests.Add(1)
		_, err := io.Copy(io.Discard, r.Body) // or r.Context would miss a hang-up
		assert.NoError(t, err)
		if es.hold != nil {
			select {
			case <-es.hold:
			case <-r.Context().Done():
				return
			}
		}
		if es.failing.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, err = fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, explainAnswer)
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	ts := newTestShell(t, func(c *config.Config) {
		c.AI.Enabled = true
		c.AI.BaseURL = srv.URL
		c.AI.Model = "test-model"
	})
	t.Cleanup(ts.ctrl.CloseExplain) // before srv.Close, which waits for requests
	return ts, es
}

// explainWait waits for the controller to reach phase. It draws no frame.
func explainWait(t *testing.T, ts *testShell, phase app.ExplainPhase) {
	t.Helper()
	waitUntilTrue(t, fmt.Sprintf("explain phase %d", phase), func() bool {
		st := ts.ctrl.Snapshot().Explain
		return st != nil && st.Phase == phase
	})
}

// explainButton returns where the button with this label was last drawn.
func explainButton(router *input.Router, label string) image.Rectangle {
	nodes := map[input.SemanticID]input.SemanticNode{}
	var n input.SemanticNode
	for _, node := range router.AppendSemantics(nil) {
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

func explainPress(ts *testShell, b image.Rectangle) {
	at := f32.Pt(float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2)
	ts.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
}

func explainRelease(ts *testShell, b image.Rectangle) {
	at := f32.Pt(float32(b.Min.X+b.Max.X)/2, float32(b.Min.Y+b.Max.Y)/2)
	ts.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
}

func explainEnter(ts *testShell) {
	ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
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

func TestExplainCommandRefusedWhenOff(t *testing.T) {
	ts := newTestShell(t, nil)
	ts.shell.paletteChosen = app.CmdExplain
	ts.frame()
	snap := ts.ctrl.Snapshot()
	assert.Nil(t, snap.Explain)
	assert.Contains(t, snap.StatusText, "Settings")
}

func TestExplainDialogBlocksCommandsAndEscapeCloses(t *testing.T) {
	ts, es := explainShell(t, false)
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
	assert.Zero(t, es.requests.Load())
}

func TestExplainDialogCancelReturnsToEditor(t *testing.T) {
	ts, es := explainShell(t, false)
	explainOpen(t, ts)
	ts.clickLabel("Cancel", 0)
	ts.frame()
	ts.frame()
	assert.Nil(t, ts.ctrl.Snapshot().Explain)
	assert.True(t, ts.focused(ts.shell.panelTag(panelEditor)), "focus did not return to the editor")
	assert.Zero(t, es.requests.Load())
}

func TestExplainDialogEnterSendsToLocalHost(t *testing.T) {
	ts, es := explainShell(t, false)
	explainOpen(t, ts)
	ts.frame()
	require.True(t, ts.focused(&ts.shell.explain.btnSend))
	assert.Zero(t, es.requests.Load(), "the preview sent a request")

	explainEnter(ts)
	ts.frame()
	explainWait(t, ts, app.ExplainDone)
	assert.EqualValues(t, 1, es.requests.Load())

	ts.frame()
	ts.frame()
	assert.True(t, ts.focused(&ts.shell.explain.btnCancel), "Close is not focused")
	ts.clickLabel("Copy", 0)
	ts.frame()
	_, copied, ok := ts.router.WriteClipboard()
	require.True(t, ok, "Copy wrote nothing")
	assert.Equal(t, explainAnswer, string(copied))
}

func TestExplainDialogRetrySendsAgain(t *testing.T) {
	ts, es := explainShell(t, false)
	es.failing.Store(true)
	explainOpen(t, ts)
	ts.clickLabel("Send", 0)
	explainWait(t, ts, app.ExplainFailed)
	ts.frame()
	es.failing.Store(false)
	ts.clickLabel("Retry", 0)
	explainWait(t, ts, app.ExplainDone)
	assert.EqualValues(t, 2, es.requests.Load())
}

func TestExplainDialogDoubleClickSendsOnce(t *testing.T) {
	for name, between := range map[string]int{"same frame": 0, "next frame": 1, "later": 3} {
		t.Run(name, func(t *testing.T) {
			ts, es := explainShell(t, true)
			explainOpen(t, ts)
			send := explainButton(&ts.router, "Send")
			require.False(t, send.Empty())
			for range 2 {
				explainPress(ts, send)
				explainRelease(ts, send)
				for range between {
					ts.frame()
				}
			}
			ts.frame()
			ts.frame()
			waitUntilTrue(t, "request", func() bool { return es.requests.Load() > 0 })
			st := ts.ctrl.Snapshot().Explain
			require.NotNil(t, st, "the second click canceled")
			assert.Equal(t, app.ExplainWaiting, st.Phase)
			assert.EqualValues(t, 1, es.requests.Load())
		})
	}
}

// The request ends just as the user goes for Cancel.
func TestExplainDialogLateCancelDoesNotAct(t *testing.T) {
	for name, failing := range map[string]bool{"failed": true, "done": false} {
		waiting := func(t *testing.T) (*testShell, *explainServer, image.Rectangle, func()) {
			ts, es := explainShell(t, true)
			es.failing.Store(failing)
			explainOpen(t, ts)
			ts.clickLabel("Send", 0)
			explainWait(t, ts, app.ExplainWaiting)
			ts.frame()
			ts.frame()
			b := explainButton(&ts.router, "Cancel")
			require.False(t, b.Empty())
			return ts, es, b, func() {
				close(es.hold)
				if failing {
					explainWait(t, ts, app.ExplainFailed)
				} else {
					explainWait(t, ts, app.ExplainDone)
				}
			}
		}
		stillOpen := func(t *testing.T, ts *testShell, es *explainServer) {
			for range 3 {
				ts.frame()
			}
			st := ts.ctrl.Snapshot().Explain
			require.NotNil(t, st, "the outcome was dismissed unseen")
			assert.NotEqual(t, app.ExplainWaiting, st.Phase)
			assert.EqualValues(t, 1, es.requests.Load())
		}
		t.Run(name+"/click before the redraw", func(t *testing.T) {
			ts, es, cancel, finish := waiting(t)
			finish()
			explainPress(ts, cancel)
			explainRelease(ts, cancel)
			stillOpen(t, ts, es)
		})
		t.Run(name+"/click across the redraw", func(t *testing.T) {
			ts, es, cancel, finish := waiting(t)
			explainPress(ts, cancel)
			ts.frame()
			finish()
			ts.frame()
			explainRelease(ts, cancel)
			stillOpen(t, ts, es)
		})
		t.Run(name+"/Enter before the redraw", func(t *testing.T) {
			ts, es, _, finish := waiting(t)
			finish()
			explainEnter(ts)
			stillOpen(t, ts, es)
		})
		t.Run(name+"/Enter across the redraw", func(t *testing.T) {
			ts, es, _, finish := waiting(t)
			ts.press(key.NameReturn, 0)
			finish()
			ts.frame()
			ts.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
			stillOpen(t, ts, es)
		})
		t.Run(name+"/click after the redraw", func(t *testing.T) {
			ts, es, cancel, finish := waiting(t)
			finish()
			ts.frame()
			ts.frame()
			explainPress(ts, cancel)
			explainRelease(ts, cancel)
			ts.frame()
			ts.frame()
			assert.Nil(t, ts.ctrl.Snapshot().Explain, "the click did not land on Close")
			assert.EqualValues(t, 1, es.requests.Load())
		})
	}
}

// Another question takes the window and its keys. The dialog then comes back
// on its default button.
func TestExplainDialogCoveredByUnsavedPrompt(t *testing.T) {
	ts, es := explainShell(t, false)
	ts.ctrl.UpdateTabContent(ts.ctrl.Snapshot().ActiveTabID, "nop\n")
	ts.frame()
	explainOpen(t, ts)
	ts.frame()
	ts.focus(&ts.shell.explain.btnCancel)

	require.False(t, ts.ctrl.RequestQuit())
	ts.frame()
	ts.frame()
	require.NotNil(t, ts.ctrl.Snapshot().Unsaved)
	assert.True(t, explainButton(&ts.router, "Send").Empty(), "the covered dialog is drawn")

	ts.press(key.NameEscape, 0)
	ts.frame()
	ts.frame()
	snap := ts.ctrl.Snapshot()
	require.Nil(t, snap.Unsaved)
	require.NotNil(t, snap.Explain, "Escape closed both")
	assert.True(t, ts.focused(&ts.shell.explain.btnSend), "not back on the default button")
	assert.Zero(t, es.requests.Load())
}

func TestExplainDialogScrollsInShell(t *testing.T) {
	ts, _ := explainShell(t, false)
	ts.w, ts.h = 860, 540
	explainOpen(t, ts)
	ts.frame()
	require.Zero(t, ts.shell.explain.list.Position.First)
	for range 5 {
		ts.press(key.NamePageDown, 0)
	}
	assert.Positive(t, ts.shell.explain.list.Position.First)
	assert.True(t, ts.focused(&ts.shell.explain.btnSend), "scrolling moved the focus")
}

func TestExplainDialogDefaultFocus(t *testing.T) {
	for _, local := range []bool{true, false} {
		for _, phase := range []app.ExplainPhase{app.ExplainPreview, app.ExplainWaiting, app.ExplainDone, app.ExplainFailed} {
			f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
			st := &app.ExplainState{Phase: phase, Dest: "host", Local: local, Model: "m"}
			f.frame(st)
			f.frame(st)
			want := &f.dialog.btnCancel
			if local && (phase == app.ExplainPreview || phase == app.ExplainFailed) {
				want = &f.dialog.btnSend
			}
			assert.True(t, f.router.Source().Focused(want), "phase %d, local %v", phase, local)
		}
	}
}

// Codex and Claude Code are remote whatever the machine they run on.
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

// Every dismiss button ends at the same right edge, and every action is left of
// all of them, whatever the phases.
func TestExplainDialogButtonPlaces(t *testing.T) {
	for _, scale := range []float32{1, 2.5} {
		f := newExplainFrames(t, "", scale, image.Pt(860, 540))
		phases := explainPhases()
		edge, dismissStart, actionEnd := 0, f.size.X, 0
		for name, labels := range explainButtons {
			f.frame(phases[name])
			f.frame(phases[name])
			dismiss := explainButton(&f.router, labels[0])
			if edge == 0 {
				edge = dismiss.Max.X
			}
			assert.Equal(t, edge, dismiss.Max.X, "%s at scale %v", name, scale)
			dismissStart = min(dismissStart, dismiss.Min.X)
			for _, action := range labels[1:] {
				actionEnd = max(actionEnd, explainButton(&f.router, action).Max.X)
			}
		}
		assert.Positive(t, actionEnd)
		assert.Less(t, actionEnd, dismissStart, "scale %v", scale)
	}
}

func TestExplainRowsNameDestination(t *testing.T) {
	local := app.ExplainState{Dest: "localhost:1", Local: true, Model: "m"}
	remote := app.ExplainState{Dest: "api.example.com", Model: "m"}
	cli := app.ExplainState{Dest: "Codex", Note: "A note."}
	localNote, remoteNote := local, remote
	localNote.Note, remoteNote.Note = "A note.", "A note."
	for _, tc := range []struct {
		st      app.ExplainState
		preview string
		tone    explainTone
		sent    string
	}{
		{local, "Sends the text below to localhost:1 on this machine (model m).", explainPlain, "Sent to localhost:1. (model m)"},
		{remote, "Sends the text below to api.example.com. It leaves this machine. (model m)", explainWarning, "Sent to api.example.com. (model m)"},
		{localNote, "Sends the text below to localhost:1 on this machine (model m). A note.", explainPlain, "Sent to localhost:1. (model m)"},
		{remoteNote, "Sends the text below to api.example.com. It leaves this machine. (model m) A note.", explainWarning, "Sent to api.example.com. (model m)"},
		{cli, "Sends the text below to Codex. It leaves this machine. A note.", explainWarning, "Sent to Codex."},
	} {
		tc.st.Phase = app.ExplainPreview
		row := explainDestination(&tc.st)
		assert.Equal(t, tc.preview, row.text)
		assert.Equal(t, tc.tone, row.tone, tc.preview)
		for _, phase := range []app.ExplainPhase{app.ExplainWaiting, app.ExplainDone, app.ExplainFailed} {
			tc.st.Phase = phase
			row := explainDestination(&tc.st)
			assert.Equal(t, tc.sent, row.text)
			assert.Equal(t, explainMuted, row.tone, tc.sent)
		}
	}
}

func TestExplainRowsShowWholePrompt(t *testing.T) {
	rows := explainRows(&app.ExplainState{Phase: app.ExplainPreview, Prompt: "first\n\n\tlast"})
	var all []string
	for _, r := range rows[1:] {
		all = append(all, r.text)
	}
	assert.Equal(t, "Prompt:\nfirst\n\n    last\nInstructions (the same every time):\n"+ai.SystemPrompt, strings.Join(all, "\n"))
}

// explainButtons are the buttons of each of explainPhases, dismiss first.
var explainButtons = map[string][]string{
	"preview": {"Cancel", "Send"}, "waiting": {"Cancel"}, "done": {"Close", "Copy"}, "failed": {"Close", "Retry"},
	"partial": {"Cancel"}, "cut off": {"Close", "Retry"},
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
		"partial": with(func(st *app.ExplainState) {
			st.Phase, st.Answer = app.ExplainWaiting, explainText(400)
		}),
		"cut off": with(func(st *app.ExplainState) {
			st.Phase, st.Answer, st.Err = app.ExplainFailed, explainText(400), "api.example.com: the reply ended early"
		}),
	}
}

func TestExplainDialogLayoutAllPhases(t *testing.T) {
	window := image.Rect(0, 0, 860, 540)
	for _, theme := range config.ListThemes("") {
		f := newExplainFrames(t, theme, 2.5, window.Max)
		for name, st := range explainPhases() {
			t.Run(theme+"/"+name, func(t *testing.T) {
				for range 3 {
					f.frame(st)
				}
				// The dialog's own size is the scrim's, which is the window's.
				gtx := newTestLayoutContext(new(op.Ops), new(input.Router), window.Dx(), window.Dy())
				gtx.Metric = uitheme.ScaleMetric(gtx.Metric, f.th.UIScale)
				panel := f.dialog.layoutPanel(gtx, f.th, st).Size
				assert.LessOrEqual(t, panel.Y, window.Dy()-gtx.Dp(64))
				assert.LessOrEqual(t, panel.X, window.Dx()-gtx.Dp(32))
				assert.Positive(t, f.dialog.viewH, "no room for the text")
				for _, label := range explainButtons[name] {
					b := explainButton(&f.router, label)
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

// The prompt, the instructions and the answer follow the AI Explain font and
// no other panel's; the frame of the dialog keeps the menu font.
func TestExplainTextUsesItsOwnFont(t *testing.T) {
	for name, st := range explainPhases() {
		for _, row := range explainRows(st) {
			assert.Contains(t, []config.FontSection{config.SectionMenu, config.SectionExplain}, row.section, "%s: %q", name, row.text)
			if row.text != "" && (row.text == st.Answer || row.text == st.Prompt || strings.HasPrefix(row.text, "You explain x86-64")) {
				assert.Equal(t, config.SectionExplain, row.section, "%s: %q", name, row.text)
			}
		}
	}

	height := func(size float32) int {
		cfg := config.DefaultConfig()
		cfg.Fonts.Explain.Size = size
		gtx := newTestLayoutContext(new(op.Ops), new(input.Router), 1280, 800)
		gtx.Constraints.Min = image.Point{}
		th := uitheme.Resolve(cfg, "", uitheme.NewFontRegistry())
		return layoutExplainRow(gtx, th, explainRow{text: "one line", section: config.SectionExplain}).Size.Y
	}
	assert.Greater(t, height(40), height(13))
}

func explainText(lines int) string {
	if lines == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("It copies a value.\n", lines), "\n")
}

func explainPartial(lines int) *app.ExplainState {
	return &app.ExplainState{Phase: app.ExplainWaiting, Dest: "localhost:1", Local: true, Answer: explainText(lines)}
}

func explainWaiting() *app.ExplainState { return explainPartial(0) }

func explainAtEnd(d *ExplainDialog) bool {
	p := d.list.Position
	return p.First+p.Count == len(d.rows) && p.OffsetLast >= 0
}

func TestExplainDialogMarksIncompleteAnswer(t *testing.T) {
	partial := explainPartial(2)
	cut := *partial
	cut.Phase, cut.Err = app.ExplainFailed, "localhost:1: cut off"
	done := *partial
	done.Phase = app.ExplainDone

	for st, mark := range map[*app.ExplainState]string{
		partial: "Incomplete: the answer is still arriving.",
		&cut:    "Incomplete answer: it stopped early.",
		&done:   "",
	} {
		assert.Equal(t, mark, explainIncomplete(st))
		var rows []string
		for _, r := range explainRows(st) {
			rows = append(rows, r.text)
		}
		assert.Contains(t, strings.Join(rows, "\n"), st.Answer)
		if st.Err != "" {
			assert.Contains(t, rows, st.Err)
		}

		f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
		f.frame(st)
		f.frame(st)
		drawn := map[string]bool{}
		for _, n := range f.router.AppendSemantics(nil) {
			drawn[n.Desc.Label] = true
		}
		assert.True(t, drawn["It copies a value."], "phase %d: the answer is not drawn", st.Phase)
		if mark != "" {
			assert.True(t, drawn[mark], "phase %d: the mark is not drawn", st.Phase)
		}
	}
}

func TestExplainDialogFollowsGrowingAnswer(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(860, 540))
	f.frame(explainWaiting())
	cancel := explainButton(&f.router, "Cancel")
	f.frame(explainPartial(2))
	assert.Zero(t, f.dialog.list.Position.First)
	assert.Equal(t, cancel, explainButton(&f.router, "Cancel"), "Cancel moved at the first text")
	viewH := f.dialog.viewH

	for _, lines := range []int{100, 200} {
		f.frame(explainPartial(lines))
		f.frame(f.dialog.shown)
		assert.True(t, explainAtEnd(f.dialog), "%d lines: not followed", lines)
		assert.Equal(t, viewH, f.dialog.viewH)
		assert.Equal(t, cancel, explainButton(&f.router, "Cancel"), "Cancel moved")
	}

	// Once the reader scrolls up, the text stays where it is.
	f.router.Queue(key.Event{Name: key.NamePageUp, State: key.Press})
	f.frame(f.dialog.shown)
	at := f.dialog.list.Position
	require.False(t, explainAtEnd(f.dialog))
	f.frame(explainPartial(300))
	assert.Equal(t, at.First, f.dialog.list.Position.First)
	assert.Equal(t, at.Offset, f.dialog.list.Position.Offset)

	// Also when it ends, with a row added above it.
	done := explainPartial(300)
	done.Phase, done.Unverified = app.ExplainDone, []string{"movzz"}
	f.frame(done)
	assert.Equal(t, at.First+1, f.dialog.list.Position.First)
}

// A reader who did not scroll sees the outcome from the top.
func TestExplainDialogShowsOutcomeFromTop(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(860, 540))
	f.frame(explainWaiting())
	f.frame(explainPartial(200))
	f.frame(explainPartial(300))
	require.True(t, explainAtEnd(f.dialog))
	cut := explainPartial(300)
	cut.Phase, cut.Err = app.ExplainFailed, "cut off"
	f.frame(cut)
	assert.Zero(t, f.dialog.list.Position.First)
}

// A click on Cancel that a new piece of the answer arrives in still counts.
func TestExplainDialogCancelAcrossPartial(t *testing.T) {
	ts, es := explainShell(t, true)
	explainOpen(t, ts)
	ts.clickLabel("Send", 0)
	explainWait(t, ts, app.ExplainWaiting)
	waitUntilTrue(t, "request", func() bool { return es.requests.Load() > 0 })
	ts.frame()
	ts.frame()

	f := newExplainFrames(t, "", 1, image.Pt(1280, 800))
	f.ctrl = ts.ctrl
	f.frame(explainPartial(1))
	f.frame(explainPartial(1))
	cancel := explainButton(&f.router, "Cancel")
	require.False(t, cancel.Empty())
	at := f32.Pt(float32(cancel.Min.X+cancel.Max.X)/2, float32(cancel.Min.Y+cancel.Max.Y)/2)
	f.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	f.frame(f.dialog.shown)
	f.frame(explainPartial(2))
	f.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	f.frame(f.dialog.shown)
	assert.Nil(t, ts.ctrl.Snapshot().Explain)
}

// A turn of the wheel that a new piece of the answer arrives in still counts.
func TestExplainDialogWheelAcrossPartial(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(860, 540))
	f.frame(explainWaiting())
	f.frame(explainPartial(100))
	f.frame(explainPartial(200))
	require.True(t, explainAtEnd(f.dialog))

	f.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(430, 270), Scroll: f32.Pt(0, -60)})
	f.frame(explainPartial(300))
	require.False(t, explainAtEnd(f.dialog), "the wheel was lost")
	at := f.dialog.list.Position
	f.frame(explainPartial(400))
	assert.Equal(t, at.First, f.dialog.list.Position.First)
	assert.Equal(t, at.Offset, f.dialog.list.Position.Offset)
}

// So does a Down key at the end, which must not end the following.
func TestExplainDialogKeyDownAcrossPartial(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(860, 540))
	f.frame(explainWaiting())
	f.frame(explainPartial(100))
	f.frame(explainPartial(200))
	require.True(t, explainAtEnd(f.dialog))

	f.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	f.frame(explainPartial(300))
	assert.True(t, explainAtEnd(f.dialog), "the key ended the following")
	f.frame(explainPartial(400))
	assert.True(t, explainAtEnd(f.dialog))
}

// From Send on, no phase and no length of text moves the button that dismisses.
func TestExplainDialogKeepsDismissPlace(t *testing.T) {
	f := newExplainFrames(t, "", 1, image.Pt(860, 540))
	f.frame(explainWaiting())
	cancel := explainButton(&f.router, "Cancel")
	require.False(t, cancel.Empty())
	for _, phase := range []app.ExplainPhase{app.ExplainWaiting, app.ExplainFailed, app.ExplainDone} {
		st := explainPartial(1)
		st.Phase = phase
		f.frame(st)
		label := "Close"
		if phase == app.ExplainWaiting {
			label = "Cancel"
		}
		assert.Equal(t, cancel.Max, explainButton(&f.router, label).Max, "phase %d", phase)
	}
}
