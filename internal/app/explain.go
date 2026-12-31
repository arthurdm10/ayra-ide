package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// explainStackSlots is how much of the stack a prompt carries.
const explainStackSlots = 8

// editorLineBreaks turns a file's text into the text the editor shows, which
// offsets refer to. A tab keeps the file's own line breaks until its first edit.
var editorLineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// editorText is text with editorLineBreaks applied. It runs on every key, and
// returns a text that has only \n as it is.
func editorText(text string) string {
	if strings.IndexByte(text, '\r') < 0 {
		return text
	}
	return editorLineBreaks.Replace(text)
}

// ExplainPhase is a step of the Explain with AI dialog.
type ExplainPhase uint8

// Explain phases.
const (
	ExplainPreview ExplainPhase = iota + 1 // the prompt is shown; nothing was sent
	ExplainWaiting                         // the request is in flight
	ExplainDone
	ExplainFailed
)

// explainRefresh is how often a growing answer is published.
const explainRefresh = 75 * time.Millisecond

// ExplainState is one immutable step of an Explain request.
type ExplainState struct {
	Phase      ExplainPhase
	Dest       string   // where the prompt goes: "localhost:11434" or "Claude Code"
	Local      bool     // an HTTP endpoint on this machine; always false for a CLI
	Model      string   // "" for a CLI, which uses its own default
	Note       string   // what else the user should know before Send; may be ""
	Prompt     string   // the exact user message
	Answer     string   // ExplainDone; incomplete in ExplainWaiting and ExplainFailed
	Unverified []string // ExplainDone: instruction words the ISA table lacks
	Err        string   // ExplainFailed
}

// explainRequest is what a preview promised and its answer is checked against.
// It is fixed when the preview opens, so that a change of Settings cannot
// redirect the prompt.
type explainRequest struct {
	provider  string
	endpoint  ai.Endpoint // without the API key
	source    string
	assembler string
}

// SetAIPolicy sets what the process environment says about AI Explain. The
// default policy locks nothing and has no API key.
func (c *Controller) SetAIPolicy(p ai.Policy) {
	c.mu.Lock()
	c.aiPolicy = p
	c.mu.Unlock()
	c.notify()
}

// aiLockLocked names what turned AI Explain off, or returns "". project is the
// open one; Snapshot has a copy already and runs every frame.
func (c *Controller) aiLockLocked(project workspace.ProjectConfig) string {
	switch {
	case c.aiPolicy.Locked:
		return "the AYRA_AI environment variable"
	case project.Unreadable:
		return "this project's .ayra.json, which could not be read"
	case project.DisableAI:
		return "this project's .ayra.json (disable_ai)"
	}
	return ""
}

// explainOffLocked returns the status text that refuses AI Explain, or "".
func (c *Controller) explainOffLocked() string {
	if by := c.aiLockLocked(c.ws.Project()); by != "" {
		return "AI Explain is turned off by " + by + "."
	}
	if !c.cfg.AI.Enabled {
		return "AI Explain is off. Turn it on in Settings."
	}
	return ""
}

// PrepareExplain opens the preview of a prompt about the lines of docID that
// the rune range touches, replacing an earlier request. The offsets count each
// line break as one rune, as the editor does, also in a CRLF file. It sends
// nothing. When it cannot open the preview, it says why in the status bar and
// leaves an open dialog as it is.
func (c *Controller) PrepareExplain(docID string, startRune, endRune int) {
	snap := c.Snapshot()

	c.mu.Lock()
	refusal := c.explainOffLocked()
	doc, _ := c.ws.DocumentByID(docID) // a missing one has nothing to explain
	gen := c.explainGen
	hasKey := c.aiPolicy.APIKey != ""
	c.mu.Unlock()

	// Without the lock: a large selection takes a while.
	var st *ExplainState
	var req explainRequest
	if refusal == "" {
		st, req, refusal = newExplain(snap, doc, startRune, endRune, hasKey)
	}
	c.openExplain(gen, doc, st, req, refusal)
}

// newExplain builds the preview of a prompt about doc, or says why it cannot.
// hasKey says that an endpoint will also get the API key.
func newExplain(snap StateSnapshot, doc workspace.Document, startRune, endRune int, hasKey bool) (st *ExplainState, req explainRequest, refusal string) {
	cfg := snap.Config.AI
	if cfg.Provider == config.AIProviderHTTP && cfg.Model == "" {
		return nil, req, "AI Explain has no model. Set one in Settings."
	}
	text := editorLineBreaks.Replace(doc.Content)
	source, firstLine := explainLines(text, startRune, endRune)
	if strings.TrimSpace(source) == "" {
		return nil, req, "Nothing to explain."
	}
	if strings.Count(source, "\n") >= ai.MaxSourceLines || len(source) > ai.MaxSourceBytes {
		return nil, req, fmt.Sprintf("Select at most %d lines to explain.", ai.MaxSourceLines)
	}

	assembler := string(snap.Assembler)
	g := ai.Grounding{
		Assembler: assembler,
		Syntax:    lang.DetectSyntaxFlavor(text, assembler),
		File:      doc.Title,
		FirstLine: firstLine,
		Source:    source,
	}
	if snap.DebugState == DebugStopped {
		g.State = explainDebugState(snap)
	}

	st = &ExplainState{Phase: ExplainPreview, Prompt: ai.BuildPrompt(g)}
	req = explainRequest{provider: cfg.Provider, source: source, assembler: assembler}
	if cli, ok := ai.LookupCLI(cfg.Provider); ok {
		st.Dest, st.Note = cli.Name, cli.Note
	} else {
		req.endpoint = ai.Endpoint{BaseURL: cfg.BaseURL, Model: cfg.Model}
		st.Dest, st.Local, st.Model = req.endpoint.Host(), req.endpoint.Local(), cfg.Model
		var notes []string
		if hasKey {
			notes = append(notes, "Your API key is sent with it.")
		}
		if !st.Local && !req.endpoint.Encrypted() {
			notes = append(notes, "The connection is not encrypted.")
		}
		st.Note = strings.Join(notes, " ")
	}
	return st, req, ""
}

// openExplain shows the preview st, or the refusal. It does neither when the
// dialog was closed or restarted since generation gen, and refuses when AI
// Explain was turned off or doc changed while the prompt was built.
func (c *Controller) openExplain(gen uint64, doc workspace.Document, st *ExplainState, req explainRequest, refusal string) {
	c.mu.Lock()
	if c.closed || c.explainGen != gen {
		c.mu.Unlock()
		return
	}
	if refusal == "" {
		refusal = c.explainOffLocked()
	}
	if now, ok := c.ws.DocumentByID(doc.ID); refusal == "" && (!ok || now.Content != doc.Content) {
		refusal = "Nothing to explain."
	}
	if refusal == "" {
		c.dropExplainLocked()
		c.explain, c.explainReq = st, req
	} else {
		c.statusKind, c.statusText = statusWarn, refusal
	}
	c.mu.Unlock()
	c.notify()
}

// explainLines returns the whole lines a rune range touches and the 1-based
// number of the first. A range that ends at column 0 does not touch that line.
// It returns "" for a range outside src.
func explainLines(src string, start, end int) (lines string, firstLine int) {
	runes := []rune(src)
	start, end = min(start, end), max(start, end)
	if start < 0 || end > len(runes) {
		return "", 0
	}
	if end > start && runes[end-1] == '\n' {
		end--
	}
	for start > 0 && runes[start-1] != '\n' {
		start--
	}
	if n := slices.Index(runes[end:], '\n'); n >= 0 {
		end += n
	} else {
		end = len(runes)
	}
	return string(runes[start:end]), 1 + strings.Count(string(runes[:start]), "\n")
}

// explainDebugState is the part of a stop a prompt may carry, as compact JSON:
// no program output, diagnostics or memory.
func explainDebugState(snap StateSnapshot) []byte {
	h := NewHeadlessSnapshot(snap)
	h.Console, h.Diagnostics = []string{}, []HeadlessDiagnostic{}
	h.Memory, h.Status = nil, ""
	h.Stack = h.Stack[:min(len(h.Stack), explainStackSlots)]

	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // the preview has to be readable: "<_start>"
	_ = enc.Encode(h)        // only strings, numbers and Hex64, which cannot fail
	return bytes.TrimSpace(b.Bytes())
}

// SendExplain sends the previewed prompt to the previewed destination, or
// tries again after a failure. In any other phase it does nothing, so a second
// press cannot send twice. It closes the dialog if AI Explain was turned off
// since the preview.
func (c *Controller) SendExplain() {
	c.mu.Lock()
	if c.closed || c.explain == nil || (c.explain.Phase != ExplainPreview && c.explain.Phase != ExplainFailed) {
		c.mu.Unlock()
		return
	}
	if off := c.explainOffLocked(); off != "" {
		c.dropExplainLocked()
		c.statusKind, c.statusText = statusWarn, off
		c.mu.Unlock()
		c.notify()
		return
	}

	st := *c.explain
	st.Phase, st.Answer, st.Err = ExplainWaiting, "", ""
	shown := &st
	c.explain = shown
	sent := fmt.Sprintf("[ai] sent %d bytes to %s", len(ai.SystemPrompt)+len(st.Prompt), st.Dest)
	if st.Model != "" {
		sent += " (model " + st.Model + ")"
	}
	c.appendLogLocked(sent)
	resent := func() { c.AppendLog(sent + " again, as it refused a streamed answer") }

	req, gen := c.explainReq, c.explainGen
	req.endpoint.APIKey = c.aiPolicy.APIKey
	timeout := time.Duration(c.cfg.AI.TimeoutSec) * time.Second
	ctx, cancel := context.WithTimeout(c.baseCtx, timeout)
	c.explainCancel = cancel
	c.wg.Go(func() {
		defer cancel()
		c.commitExplain(gen, req.ask(ctx, *shown, timeout, c.explainPartials(ctx, shown), resent))
	})
	c.mu.Unlock()
	c.notify()
}

// explainPartials returns the func that takes the growing answer of the request
// shown as waiting. It publishes the latest text once per explainRefresh, for as
// long as the dialog still shows what this request published last: not after it
// was closed, restarted or retried, and not over the outcome.
func (c *Controller) explainPartials(ctx context.Context, shown *ExplainState) func(string) {
	var latest string // latest, pending and shown are guarded by c.mu
	pending := false
	publish := func() {
		select {
		case <-time.After(explainRefresh):
		case <-ctx.Done():
		}
		c.mu.Lock()
		pending = false
		if c.closed || c.explain != shown {
			c.mu.Unlock()
			return
		}
		st := *shown
		st.Answer = latest
		shown = &st
		c.explain = shown
		c.mu.Unlock()
		c.notify()
	}
	return func(text string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		latest = text
		if !pending {
			pending = true
			c.wg.Go(publish)
		}
	}
}

// ask makes the request and returns the state that follows st. onText gets the
// growing answer of an HTTP endpoint, and onResend is called when the prompt
// goes to it a second time.
func (r explainRequest) ask(ctx context.Context, st ExplainState, timeout time.Duration, onText func(string), onResend func()) *ExplainState {
	var answer string
	var err error
	cli, isCLI := ai.LookupCLI(r.provider)
	if isCLI {
		answer, err = cli.Complete(ctx, ai.SystemPrompt, st.Prompt)
	} else {
		answer, err = ai.Complete(ctx, r.endpoint, ai.SystemPrompt, st.Prompt, onText, onResend)
	}
	if err == nil {
		st.Phase, st.Answer = ExplainDone, answer
		st.Unverified = ai.UnverifiedMnemonics(answer, r.source, r.assembler)
		return &st
	}
	st.Phase, st.Answer = ExplainFailed, answer
	switch {
	// Not err: a failed dial also matches DeadlineExceeded, long before ours.
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && answer != "":
		st.Err = fmt.Sprintf("%s did not finish the answer in %d s. Try again, or raise ai.timeout_sec.", st.Dest, int(timeout.Seconds()))
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		st.Err = fmt.Sprintf("No answer from %s after %d s. The model may still be loading; try again.", st.Dest, int(timeout.Seconds()))
	case isCLI:
		st.Err = err.Error() // names the CLI already
	default:
		st.Err = st.Dest + ": " + err.Error()
	}
	return &st
}

// commitExplain publishes the outcome of the request started in generation
// gen, unless the dialog was closed or restarted since.
func (c *Controller) commitExplain(gen uint64, st *ExplainState) {
	c.mu.Lock()
	if c.closed || c.explainGen != gen {
		c.mu.Unlock()
		return
	}
	c.explain = st
	c.mu.Unlock()
	c.notify()
}

// CloseExplain closes the dialog and cancels a request in flight.
func (c *Controller) CloseExplain() {
	c.mu.Lock()
	c.dropExplainLocked()
	c.mu.Unlock()
	c.notify()
}

// dropExplainLocked clears the dialog, cancels its request and makes sure a
// late answer is not shown.
func (c *Controller) dropExplainLocked() {
	if c.explainCancel != nil {
		c.explainCancel()
	}
	c.explainGen++
	c.explain, c.explainReq, c.explainCancel = nil, explainRequest{}, nil
}
