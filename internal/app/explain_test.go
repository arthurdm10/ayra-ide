package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// requestLog is what a fake AI server received.
type requestLog struct {
	mu    sync.Mutex
	auth  []string
	users []string // the user message of each request
}

func (l *requestLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.users)
}

func (l *requestLog) only(t *testing.T) (auth, user string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	require.Len(t, l.users, 1)
	return l.auth[0], l.users[0]
}

func explainReply(content string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		// A client that went away is not this server's concern.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": content}}},
		})
	}
}

// explainServer starts a fake AI server; a nil reply answers "`mov` copies.".
func explainServer(t *testing.T, reply http.HandlerFunc) (*httptest.Server, *requestLog) {
	t.Helper()
	if reply == nil {
		reply = explainReply("`mov` copies.")
	}
	got := &requestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NoError(t, json.Unmarshal(raw, &body))
		user := ""
		for _, m := range body.Messages {
			if m.Role == "user" {
				user = m.Content
			}
		}
		got.mu.Lock()
		got.auth = append(got.auth, r.Header.Get("Authorization"))
		got.users = append(got.users, user)
		got.mu.Unlock()
		reply(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func explainConfig(baseURL string) config.Config {
	cfg := config.DefaultConfig()
	cfg.AI = config.AIConfig{Enabled: true, BaseURL: baseURL, Model: "m", TimeoutSec: 5}
	return cfg
}

// explainFixture returns a controller whose config points at an httptest
// server, the active tab holding src (untouched when ""), and the requests the server received.
// reply decides each response; nil answers 200 with the content "`mov` copies.".
func explainFixture(t *testing.T, src string, reply http.HandlerFunc) (ctrl *Controller, tabID string, got *requestLog) {
	t.Helper()
	srv, got := explainServer(t, reply)
	ctrl = newTestController(t, explainConfig(srv.URL+"/v1"), nil, nil)
	tabID = activeTab(ctrl)
	if src != "" { // unsaved text would hold back opening a folder
		ctrl.UpdateTabContent(tabID, src)
	}
	return ctrl, tabID, got
}

func waitExplain(t *testing.T, ctrl *Controller, phase ExplainPhase) *ExplainState {
	t.Helper()
	var st *ExplainState
	waitUntil(t, 5*time.Second, "explain phase", func() bool {
		st = ctrl.Snapshot().Explain
		return st != nil && st.Phase == phase
	})
	return st
}

func requirePreview(t *testing.T, ctrl *Controller) *ExplainState {
	t.Helper()
	s := ctrl.Snapshot()
	require.NotNil(t, s.Explain, s.StatusText)
	require.Equal(t, ExplainPreview, s.Explain.Phase)
	return s.Explain
}

func TestExplainRefusals(t *testing.T) {
	const mov = "mov rax, 1"
	long := strings.Repeat("nop\n", 100) + "nop"
	setAI := func(fn func(*config.AIConfig)) func(*Controller) {
		return func(c *Controller) { c.UpdateConfig(func(cfg *config.Config) { fn(&cfg.AI) }) }
	}
	tests := []struct {
		name       string
		src        string
		setup      func(*Controller)
		doc        string // "" is the active tab
		start, end int
		want       string
	}{
		{name: "disabled", src: mov, setup: setAI(func(a *config.AIConfig) { a.Enabled = false }), want: "Settings"},
		{name: "locked", src: mov, setup: func(c *Controller) { c.SetAIPolicy(ai.Policy{Locked: true}) }, want: "AYRA_AI"},
		{name: "no model", src: mov, setup: setAI(func(a *config.AIConfig) { a.Model = "" }), want: "model"},
		{name: "too many lines", src: long, end: len(long), want: "at most 100 lines"},
		{name: "too many bytes", src: "# " + strings.Repeat("x", ai.MaxSourceBytes), want: "at most 100 lines"},
		{name: "blank", src: "\n \n", end: 3, want: "Nothing to explain"},
		{name: "stale offsets", src: mov, start: 500, end: 900, want: "Nothing to explain"},
		{name: "negative offset", src: mov, start: -1, end: 3, want: "Nothing to explain"},
		{name: "missing document", src: mov, doc: "no-such-tab", want: "Nothing to explain"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl, tab, got := explainFixture(t, tt.src, nil)
			if tt.setup != nil {
				tt.setup(ctrl)
			}
			if tt.doc != "" {
				tab = tt.doc
			}
			ctrl.PrepareExplain(tab, tt.start, tt.end)
			s := ctrl.Snapshot()
			assert.Nil(t, s.Explain)
			assert.Equal(t, statusWarn, s.StatusKind)
			assert.Contains(t, s.StatusText, tt.want)
			assert.Equal(t, tt.name == "locked", s.AILock != "")
			assert.Zero(t, got.count())
		})
	}
}

func TestExplainProjectLock(t *testing.T) {
	ctrl, _, got := explainFixture(t, "", nil)
	dir := t.TempDir()
	file := filepath.Join(dir, workspace.ProjectFileName)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("nop\n"), 0o644))
	require.NoError(t, os.WriteFile(file, []byte(`{"disable_ai": true}`), 0o644))
	waitForWorkspaceOpen(t, ctrl, dir)

	ctrl.PrepareExplain(activeTab(ctrl), 0, 0)
	s := ctrl.Snapshot()
	assert.Nil(t, s.Explain)
	assert.Equal(t, "this project's .ayra.json (disable_ai)", s.AILock)
	assert.Equal(t, "AI Explain is turned off by this project's .ayra.json (disable_ai).", s.StatusText)
	assert.Zero(t, got.count())
}

func TestExplainBrokenProjectFileLocks(t *testing.T) {
	const lock = "this project's .ayra.json, which could not be read"
	broken := map[string]string{
		"malformed": `{"disable_ai": true`,
		"oversized": strings.Repeat(" ", 1<<20+1),
	}
	for name, content := range broken {
		t.Run(name, func(t *testing.T) {
			ctrl, _, _ := explainFixture(t, "", nil)
			dir := t.TempDir()
			file := filepath.Join(dir, workspace.ProjectFileName)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte("nop\n"), 0o644))
			require.NoError(t, os.WriteFile(file, []byte(`{"tests_dir": "cases"}`), 0o644))
			waitForWorkspaceOpen(t, ctrl, dir)
			require.Empty(t, ctrl.Snapshot().AILock)

			require.NoError(t, os.WriteFile(file, []byte(content), 0o644))
			ctrl.RefreshWorkspace()
			waitUntil(t, 3*time.Second, "lock", func() bool { return ctrl.Snapshot().AILock == lock })
			if name == "oversized" {
				assert.Equal(t, "cases", ctrl.Snapshot().Project.TestsDir, "a failed reload keeps the other settings")
			}
			ctrl.PrepareExplain(activeTab(ctrl), 0, 0)
			assert.Nil(t, ctrl.Snapshot().Explain)

			require.NoError(t, os.WriteFile(file, []byte(`{}`), 0o644))
			ctrl.RefreshWorkspace()
			waitUntil(t, 3*time.Second, "unlock", func() bool { return ctrl.Snapshot().AILock == "" })
		})
	}

	t.Run("opened malformed", func(t *testing.T) {
		ctrl, _, _ := explainFixture(t, "", nil)
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, workspace.ProjectFileName), []byte("{"), 0o644))
		waitForWorkspaceOpen(t, ctrl, dir)
		assert.Equal(t, lock, ctrl.Snapshot().AILock)
	})
}

func TestExplainPreviewSendsNothing(t *testing.T) {
	const src = "a\nmov rax, 1\nadd rax, 2\nz"
	ctrl, tab, got := explainFixture(t, src, nil)
	host := strings.TrimSuffix(strings.TrimPrefix(ctrl.Snapshot().Config.AI.BaseURL, "http://"), "/v1")
	line3 := strings.Index(src, "add")

	ctrl.PrepareExplain(tab, 5, line3+3)
	st := requirePreview(t, ctrl)
	assert.Contains(t, st.Prompt, "mov rax, 1\nadd rax, 2")
	assert.Contains(t, st.Prompt, "lines 2-3")
	assert.Contains(t, st.Prompt, "not paused")
	assert.NotContains(t, st.Prompt, "\nz")
	assert.Equal(t, host, st.Dest)
	assert.True(t, st.Local)
	assert.Equal(t, "m", st.Model)
	assert.Empty(t, st.Note)

	for name, sel := range map[string][2]int{
		"caret":                  {5, 5},
		"ends at column 0":       {5, line3},
		"starts at end of line":  {line3 - 1, line3 - 1},
		"backwards":              {line3, 5},
		"line break at line end": {line3 - 1, line3},
	} {
		ctrl.PrepareExplain(tab, sel[0], sel[1])
		p := requirePreview(t, ctrl).Prompt
		assert.Contains(t, p, "line 2\n", name)
		assert.NotContains(t, p, "add rax, 2", name)
	}

	// Offsets count runes, not bytes.
	ctrl.UpdateTabContent(tab, "# ééééé\nmov rax, 1")
	ctrl.PrepareExplain(tab, 8, 8)
	assert.Contains(t, requirePreview(t, ctrl).Prompt, "line 2\n")
	assert.Zero(t, got.count())
}

func TestExplainPreviewNotesKeyAndPlainHTTP(t *testing.T) {
	const key, plain = "Your API key is sent with it.", "The connection is not encrypted."
	for _, tt := range []struct{ url, key, want string }{
		{"http://localhost:1/v1", "", ""},
		{"http://localhost:1/v1", "sekret", key},
		{"https://api.example.com/v1", "", ""},
		{"https://api.example.com/v1", "sekret", key},
		{"http://api.example.com/v1", "", plain},
		{"HTTP://api.example.com/v1", "sekret", key + " " + plain},
	} {
		ctrl := newTestController(t, explainConfig(tt.url), nil, nil)
		ctrl.SetAIPolicy(ai.Policy{APIKey: tt.key})
		ctrl.UpdateTabContent(activeTab(ctrl), "mov rax, 1")
		ctrl.PrepareExplain(activeTab(ctrl), 0, 0)
		st := requirePreview(t, ctrl)
		assert.Equal(t, tt.want, st.Note, "%s, key %q", tt.url, tt.key)
		assert.NotContains(t, fmt.Sprintf("%+v", *st), "sekret")
	}
}

func TestExplainMisspelledProjectLock(t *testing.T) {
	ctrl, _, _ := explainFixture(t, "", nil)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, workspace.ProjectFileName), []byte(`{"disableAI": true}`), 0o644))
	waitForWorkspaceOpen(t, ctrl, dir)
	assert.Equal(t, "this project's .ayra.json (disable_ai)", ctrl.Snapshot().AILock)
	assert.Contains(t, strings.Join(ctrl.Snapshot().Logs, "\n"), `unknown key "disableAI"`)
}

func TestExplainSendAndCrossCheck(t *testing.T) {
	const answer = "`mov` copies; `fakeop` does not exist"
	ctrl, tab, got := explainFixture(t, "mov rax, 1", explainReply(answer))
	ctrl.SetAIPolicy(ai.Policy{APIKey: "sekret"})
	ctrl.PrepareExplain(tab, 0, 0)
	preview := requirePreview(t, ctrl)
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainDone)

	assert.Equal(t, answer, st.Answer)
	assert.Equal(t, []string{"fakeop"}, st.Unverified)
	assert.Equal(t, ExplainPreview, preview.Phase, "a published state must not change")
	auth, user := got.only(t)
	assert.Equal(t, preview.Prompt, user)
	assert.Equal(t, "Bearer sekret", auth)

	s := ctrl.Snapshot()
	assert.NotContains(t, strings.Join(s.Logs, "\n")+s.StatusText+st.Prompt+st.Err, "sekret")
	assert.True(t, slices.ContainsFunc(s.Logs, func(l string) bool {
		return strings.HasPrefix(l, "[ai] sent ") && strings.HasSuffix(l, " bytes to "+st.Dest+" (model m)")
	}), "logs: %v", s.Logs)
}

// The Console is the record of what left the machine, the second request too.
func TestExplainLogsRequestWithoutStream(t *testing.T) {
	var refused atomic.Bool
	ctrl, tab, got := explainFixture(t, "nop", func(w http.ResponseWriter, r *http.Request) {
		if !refused.Swap(true) {
			http.Error(w, "no streaming", http.StatusBadRequest)
			return
		}
		explainReply("ok")(w, r)
	})
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainDone)

	assert.Equal(t, 2, got.count())
	var sent []string
	for _, l := range ctrl.Snapshot().Logs {
		if strings.HasPrefix(l, "[ai] sent ") {
			sent = append(sent, l)
		}
	}
	require.Len(t, sent, 2)
	assert.True(t, strings.HasPrefix(sent[1], sent[0]+" again"), sent[1])
	assert.Contains(t, sent[1], st.Dest)
}

func TestExplainGroundedInStop(t *testing.T) {
	srv, _ := explainServer(t, nil)
	stack := make([]debug.StackSlot, 12)
	for i := range stack {
		stack[i] = debug.StackSlot{Offset: 8 * i, Value: uint64(0xbeef00 + i)}
	}
	dbg := &fakeDebugEngine{available: true, startEvents: stoppedAt(debug.Snapshot{
		Line: 1, RIP: 0x401000, CurrentInsn: "jmp 0x401000 <_start>",
		Registers: []debug.RegisterEntry{{Name: "RAX", Value: 0x2a}},
		Stack:     stack,
	})}
	backend := &fakeBackend{kind: toolchain.KindGAS, available: true, baseDir: t.TempDir()}
	ctrl := newTestController(t, explainConfig(srv.URL+"/v1"), []toolchain.Backend{backend}, dbg)
	tab := activeTab(ctrl)
	ctrl.UpdateTabContent(tab, "mov $1, %rax\n")
	ctrl.StartDebug("mov $1, %rax\n", tab)
	waitUntil(t, 2*time.Second, "stop", func() bool {
		s := ctrl.Snapshot()
		return !s.Busy && s.DebugState == DebugStopped
	})
	ctrl.AppendLog("secret-output")
	ctrl.setStatus(statusOk, "secret-status")

	ctrl.PrepareExplain(tab, 0, 0)
	p := requirePreview(t, ctrl).Prompt
	assert.Contains(t, p, `"name":"rax","value":"0x000000000000002a"`)
	assert.Contains(t, p, "the program is paused")
	assert.Contains(t, p, "jmp 0x401000 <_start>")
	assert.Contains(t, p, "beef07")
	assert.NotContains(t, p, "beef08", "only the top 8 slots")
	assert.NotContains(t, p, "secret-")
	assert.NotContains(t, p, `"memory"`)
}

func TestExplainEndpointDown(t *testing.T) {
	ctrl, tab, _ := explainFixture(t, "nop", nil)
	srv, _ := explainServer(t, nil)
	srv.Close()
	ctrl.UpdateConfig(func(c *config.Config) { c.AI.BaseURL = srv.URL + "/v1" })
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainFailed)
	assert.True(t, strings.HasPrefix(st.Err, st.Dest+": "), st.Err)
	assert.Equal(t, strings.TrimPrefix(srv.URL, "http://"), st.Dest)

	ctrl.SendExplain()
	waitUntil(t, 5*time.Second, "second failure", func() bool {
		s := ctrl.Snapshot()
		sent := 0
		for _, l := range s.Logs {
			if strings.HasPrefix(l, "[ai] sent ") {
				sent++
			}
		}
		return sent == 2 && s.Explain != st && s.Explain.Phase == ExplainFailed
	})
}

func TestExplainRetryAfterFailure(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	var failed atomic.Bool
	ctrl, tab, got := explainFixture(t, "nop", func(w http.ResponseWriter, r *http.Request) {
		if !failed.Swap(true) {
			http.Error(w, "loading", http.StatusServiceUnavailable)
			return
		}
		<-release
		explainReply("ok")(w, r)
	})
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	assert.Contains(t, waitExplain(t, ctrl, ExplainFailed).Err, "loading")

	ctrl.SendExplain()
	st := ctrl.Snapshot().Explain
	require.NotNil(t, st)
	assert.Equal(t, ExplainWaiting, st.Phase)
	assert.Empty(t, st.Err)
	once.Do(func() { close(release) })
	assert.Equal(t, "ok", waitExplain(t, ctrl, ExplainDone).Answer)
	assert.Equal(t, 2, got.count())
}

func TestExplainTimeout(t *testing.T) {
	ctrl, tab, _ := explainFixture(t, "nop", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctrl.mu.Lock()
	ctrl.cfg.AI.TimeoutSec = 1 // below what Normalize allows, to keep the test short
	ctrl.mu.Unlock()
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainFailed)
	assert.Equal(t, "No answer from "+st.Dest+" after 1 s. The model may still be loading; try again.", st.Err)
}

// explainHanging streams the start of an answer and then hangs until the client
// goes away, after sending one more chunk for each value on more.
func explainHanging(more <-chan string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		rc := http.NewResponseController(w)
		text := "`mov` copies; `fakeop`"
		for {
			// A client that went away is not this server's concern.
			_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", text)
			_ = rc.Flush()
			select {
			case text = <-more:
			case <-r.Context().Done():
				return
			}
		}
	}
}

func waitExplainAnswer(t *testing.T, ctrl *Controller, answer string) *ExplainState {
	t.Helper()
	var st *ExplainState
	waitUntil(t, 5*time.Second, "partial answer", func() bool {
		st = ctrl.Snapshot().Explain
		return st != nil && st.Answer == answer
	})
	return st
}

func TestExplainPartialAnswers(t *testing.T) {
	more := make(chan string)
	ctrl, tab, _ := explainFixture(t, "nop", explainHanging(more))
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	first := waitExplainAnswer(t, ctrl, "`mov` copies; `fakeop`")
	assert.Equal(t, ExplainWaiting, first.Phase)
	assert.Empty(t, first.Unverified, "checked before the answer was finished")

	more <- " does not exist"
	second := waitExplainAnswer(t, ctrl, "`mov` copies; `fakeop` does not exist")
	assert.Equal(t, ExplainWaiting, second.Phase)
	assert.Equal(t, "`mov` copies; `fakeop`", first.Answer, "a published state must not change")
}

func TestExplainTimeoutKeepsPartialAnswer(t *testing.T) {
	ctrl, tab, _ := explainFixture(t, "nop", explainHanging(nil))
	ctrl.mu.Lock()
	ctrl.cfg.AI.TimeoutSec = 1
	ctrl.mu.Unlock()
	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainFailed)
	assert.Equal(t, "`mov` copies; `fakeop`", st.Answer)
	assert.Empty(t, st.Unverified)
	assert.Equal(t, st.Dest+" did not finish the answer in 1 s. Try again, or raise ai.timeout_sec.", st.Err)
	ctrl.wg.Wait()
	assert.Same(t, st, ctrl.Snapshot().Explain, "a partial answer replaced the outcome")

	ctrl.SendExplain() // Retry starts over
	again := ctrl.Snapshot().Explain
	assert.Equal(t, ExplainWaiting, again.Phase)
	assert.Empty(t, again.Answer)
}

func TestExplainNoPartialAfterClose(t *testing.T) {
	ctrl, tab, _ := explainFixture(t, "nop", nil)
	ctrl.PrepareExplain(tab, 0, 0)
	shown := ctrl.Snapshot().Explain
	publish := ctrl.explainPartials(t.Context(), shown)
	publish("late")
	ctrl.CloseExplain()
	ctrl.wg.Wait()
	assert.Nil(t, ctrl.Snapshot().Explain)

	// Nor over the preview that replaced the request's own.
	ctrl.PrepareExplain(tab, 0, 0)
	publish("later")
	ctrl.wg.Wait()
	assert.Empty(t, requirePreview(t, ctrl).Answer)
}

func TestEveryProviderResolves(t *testing.T) {
	for provider, want := range map[string]bool{
		config.AIProviderClaude: true,
		config.AIProviderCodex:  true,
		config.AIProviderHTTP:   false,
	} {
		_, ok := ai.LookupCLI(provider)
		assert.Equal(t, want, ok, provider)
	}
}

func TestExplainCloseCancels(t *testing.T) {
	for _, restart := range []bool{false, true} {
		returned := make(chan struct{})
		ctrl, tab, got := explainFixture(t, "nop", func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
			close(returned)
		})
		ctrl.PrepareExplain(tab, 0, 0)
		ctrl.SendExplain()
		waitUntil(t, 5*time.Second, "request", func() bool { return got.count() == 1 })
		require.Equal(t, ExplainWaiting, waitExplain(t, ctrl, ExplainWaiting).Phase)

		check := func() {
			if restart {
				requirePreview(t, ctrl)
			} else {
				require.Nil(t, ctrl.Snapshot().Explain)
			}
		}
		if restart {
			ctrl.PrepareExplain(tab, 0, 0)
		} else {
			ctrl.CloseExplain()
		}
		check()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "the request was not cancelled")
		}
		ctrl.wg.Wait() // the request's goroutine has published what it will
		check()
	}
}

// An answer that arrived just before the cancel must be dropped as well.
func TestExplainLateAnswerIsDropped(t *testing.T) {
	ctrl, tab, _ := explainFixture(t, "nop", nil)
	late := &ExplainState{Phase: ExplainDone, Answer: "late"}
	ctrl.PrepareExplain(tab, 0, 0)
	gen := ctrl.explainGen

	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.commitExplain(gen, late)
	requirePreview(t, ctrl)

	gen = ctrl.explainGen
	ctrl.CloseExplain()
	ctrl.commitExplain(gen, late)
	assert.Nil(t, ctrl.Snapshot().Explain)
}

func TestExplainSendIgnoredWhenNothingPending(t *testing.T) {
	release := make(chan struct{})
	ctrl, tab, got := explainFixture(t, "nop", func(w http.ResponseWriter, r *http.Request) {
		<-release
		explainReply("ok")(w, r)
	})
	ctrl.SendExplain()
	assert.Nil(t, ctrl.Snapshot().Explain)

	ctrl.PrepareExplain(tab, 0, 0)
	ctrl.SendExplain()
	ctrl.SendExplain()
	close(release)
	waitExplain(t, ctrl, ExplainDone)
	ctrl.SendExplain()
	ctrl.wg.Wait()
	assert.Equal(t, 1, got.count())
}

func TestExplainKeepsPreviewedDestination(t *testing.T) {
	ctrl, tab, first := explainFixture(t, "nop", nil)
	second, other := explainServer(t, nil)
	ctrl.PrepareExplain(tab, 0, 0)
	preview := requirePreview(t, ctrl)
	ctrl.UpdateConfig(func(c *config.Config) { c.AI.BaseURL, c.AI.Model = second.URL+"/v1", "other" })
	ctrl.UpdateTabContent(tab, "ret")
	ctrl.SendExplain()
	st := waitExplain(t, ctrl, ExplainDone)
	assert.Equal(t, preview.Dest, st.Dest)
	assert.Equal(t, "m", st.Model)
	_, user := first.only(t)
	assert.Equal(t, preview.Prompt, user)
	assert.Zero(t, other.count())
}

func TestExplainLockAppliesAtSend(t *testing.T) {
	for want, turnOff := range map[string]func(*Controller){
		"AYRA_AI":  func(c *Controller) { c.SetAIPolicy(ai.Policy{Locked: true}) },
		"Settings": func(c *Controller) { c.UpdateConfig(func(cfg *config.Config) { cfg.AI.Enabled = false }) },
	} {
		ctrl, tab, got := explainFixture(t, "nop", nil)
		ctrl.PrepareExplain(tab, 0, 0)
		requirePreview(t, ctrl)
		turnOff(ctrl)
		ctrl.SendExplain()
		s := ctrl.Snapshot()
		assert.Nil(t, s.Explain)
		assert.Equal(t, statusWarn, s.StatusKind)
		assert.Contains(t, s.StatusText, want)
		ctrl.wg.Wait()
		assert.Zero(t, got.count())
	}
}

func TestExplainAILockAllocs(t *testing.T) {
	ctrl := newTestController(t, config.DefaultConfig(), nil, nil)
	project := workspace.ProjectConfig{DisableAI: true}
	assert.Zero(t, testing.AllocsPerRun(100, func() { _ = ctrl.aiLockLocked(project) }))
}

// The editor shows "\n" for every line break, so its offsets are not those of
// the file.
func TestExplainFileLineBreaks(t *testing.T) {
	for name, eol := range map[string]string{"CRLF": "\r\n", "CR": "\r", "LF": "\n"} {
		for _, first := range []string{"nop", "# ééé 日本語"} {
			t.Run(name+" "+first, func(t *testing.T) {
				var file, shown strings.Builder
				file.WriteString(first + eol)
				shown.WriteString(first + "\n")
				for i := 2; i <= 60; i++ {
					fmt.Fprintf(&file, "mov rax, %d%s", i, eol)
					fmt.Fprintf(&shown, "mov rax, %d\n", i)
				}
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(file.String()), 0o644))
				ctrl, _, _ := explainFixture(t, "", nil)
				waitForWorkspaceOpen(t, ctrl, dir)
				require.NoError(t, ctrl.OpenFile("main.s"))
				require.Equal(t, file.String(), ctrl.Snapshot().ActiveContent, "the tab keeps the file's line breaks")

				before, _, found := strings.Cut(shown.String(), "mov rax, 50")
				require.True(t, found)
				start := utf8.RuneCountInString(before)
				ctrl.PrepareExplain(activeTab(ctrl), start, start+len("mov rax, 50\nmov"))
				p := requirePreview(t, ctrl).Prompt
				assert.Contains(t, p, "File: main.s, lines 50-51\n")
				assert.Contains(t, p, "asm\nmov rax, 50\nmov rax, 51\n```")
			})
		}
	}
}

// What changes while the prompt is built, without the lock, still counts.
func TestExplainRechecksBeforePreview(t *testing.T) {
	tests := []struct {
		name   string
		change func(c *Controller, tab string)
		want   string // status; "" when the preview is dropped silently
	}{
		{"locked", func(c *Controller, _ string) { c.SetAIPolicy(ai.Policy{Locked: true}) }, "AYRA_AI"},
		{"edited", func(c *Controller, tab string) { c.UpdateTabContent(tab, "ret") }, "Nothing to explain"},
		{"closed", func(c *Controller, _ string) { c.CloseExplain() }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl, tab, _ := explainFixture(t, "nop", nil)
			doc, ok := ctrl.ws.DocumentByID(tab)
			require.True(t, ok)
			gen := ctrl.explainGen
			st, req, refusal := newExplain(ctrl.Snapshot(), doc, 0, 0, false)
			require.Empty(t, refusal)

			tt.change(ctrl, tab)
			ctrl.openExplain(gen, doc, st, req, refusal)
			s := ctrl.Snapshot()
			assert.Nil(t, s.Explain)
			if tt.want == "" {
				assert.NotEqual(t, statusWarn, s.StatusKind)
			} else {
				assert.Contains(t, s.StatusText, tt.want)
			}
		})
	}
}
