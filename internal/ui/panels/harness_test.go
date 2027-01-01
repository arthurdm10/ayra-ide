package panels

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

// TestMain keeps every test from opening a real dialog on the desktop, and from
// filling its trash: the gio found first always fails.
func TestMain(m *testing.M) {
	runPicker = func(context.Context, filedialog.Request) (string, error) { return "", filedialog.ErrCanceled }
	bin, err := os.MkdirTemp("", "ayra-fake-gio-")
	if err == nil {
		err = os.WriteFile(filepath.Join(bin, "gio"), []byte("#!/bin/sh\necho no trash in tests >&2\nexit 1\n"), 0o755)
	}
	if err == nil {
		err = os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(bin)
	os.Exit(code)
}

// testShell drives a Shell through a real input router, the way the window
// does, so key and focus behavior is tested end to end.
type testShell struct {
	heldFrames int     // frames clickLabel keeps the button down
	desktop    float32 // the desktop's own scaling, under ui_scale; 0 is none
	t          testing.TB
	ctrl       *app.Controller
	shell      *Shell
	dbg        *stubDebugEngine
	router     input.Router
	ops        op.Ops
	cfgPath    string
	w, h       int
	now        time.Time    // the frame clock; the zero time unless a test sets it
	redraws    atomic.Int64 // redraws the controller asked the window for
}

// newTestShell builds a Shell on a controller that persists to a temp
// config.json. mutate may adjust the starting config.
func newTestShell(t testing.TB, mutate func(*config.Config)) *testShell {
	t.Helper()
	return newTestShellWithThemes(t, "", mutate)
}

// newTestShellWithThemes is newTestShell with a folder for custom themes.
func newTestShellWithThemes(t testing.TB, themesDir string, mutate func(*config.Config)) *testShell {
	t.Helper()
	cfg := config.DefaultConfig()
	if mutate != nil {
		mutate(&cfg)
	}
	ts := &testShell{t: t, dbg: newStubDebugEngine(), cfgPath: filepath.Join(t.TempDir(), "config.json"), w: 1280, h: 800}
	ts.ctrl = app.NewController(cfg, ts.cfgPath, themesDir,
		[]toolchain.Backend{stubToolchainBackend{kind: toolchain.KindGAS}}, ts.dbg, func() { ts.redraws.Add(1) })
	t.Cleanup(ts.ctrl.Close)
	ts.shell = NewShell(ts.ctrl, uitheme.NewFontRegistry())
	ts.shell.inspectorHidden = false // it starts closed, and most tests read it
	t.Cleanup(ts.shell.Close)
	ts.frame()
	return ts
}

func (ts *testShell) frame() {
	ts.ops.Reset()
	gtx := newTestLayoutContext(&ts.ops, &ts.router, ts.w, ts.h)
	if ts.desktop > 0 {
		gtx.Metric = uitheme.ScaleMetric(gtx.Metric, ts.desktop)
	}
	gtx.Now = ts.now
	ts.shell.Layout(gtx)
	ts.router.Frame(&ts.ops)
}

// press delivers one key press and runs a frame.
func (ts *testShell) press(name key.Name, mods key.Modifiers) {
	ts.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	ts.frame()
}

// focus moves focus to tag and settles it over two frames.
func (ts *testShell) focus(tag event.Tag) {
	ts.t.Helper()
	ts.router.Source().Execute(key.FocusCmd{Tag: tag})
	ts.frame()
	ts.frame()
}

func (ts *testShell) focused(tag event.Tag) bool {
	return ts.router.Source().Focused(tag)
}

func (ts *testShell) scale() float32 {
	return ts.ctrl.Snapshot().Config.Accessibility.UIScale
}

// answerDialog makes the next file dialogs of e return path and err, and returns
// a channel of the requests made.
func answerDialog(e *ExplorerPanel, path string, err error) <-chan filedialog.Request {
	asked := make(chan filedialog.Request, 8)
	e.dialog = func(_ context.Context, req filedialog.Request) (string, error) {
		asked <- req
		return path, err
	}
	return asked
}

// waitDialog waits for the open file dialog to be answered and acted on.
func waitDialog(t *testing.T, e *ExplorerPanel) {
	t.Helper()
	waitUntilTrue(t, "dialog over", func() bool { return !e.pickerBusy.Load() })
}
