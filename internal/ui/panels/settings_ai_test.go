package panels

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/widget"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (ts *testShell) settingsAISaved() config.AIConfig {
	ts.t.Helper()
	cfg, _, err := config.Load(ts.cfgPath)
	require.NoError(ts.t, err)
	return cfg.AI
}

func TestSettingsAIToggle(t *testing.T) {
	ts, _ := openSettings(t)
	require.False(t, ts.ctrl.Snapshot().Config.AI.Enabled, "off by default")

	// "OFF" is on several rows; the AI one is the last.
	ts.clickAt(center(ts.lastBounds("OFF")))
	assert.True(t, ts.ctrl.Snapshot().Config.AI.Enabled)
	assert.True(t, ts.settingsAISaved().Enabled)

	ts.ctrl.SetAIPolicy(ai.Policy{Locked: true})
	ts.frame()
	ts.clickAt(center(ts.lastBounds("LOCKED")))
	assert.True(t, ts.ctrl.Snapshot().Config.AI.Enabled, "locked: the click changes nothing")
}

func TestSettingsAIProvider(t *testing.T) {
	ts, m := openSettingsTab(t, tabAppearance, func(c *config.Config) {
		c.AI.BaseURL, c.AI.Model = "http://localhost:1234/v1", "llama3.2"
	})
	require.Equal(t, "http://localhost:1234/v1", m.ai.endpoint.Text())
	require.Equal(t, "llama3.2", m.ai.model.Text())

	ts.clickLabel("○ Claude Code", 0)
	assert.Equal(t, config.AIProviderClaude, ts.settingsAISaved().Provider)
	assert.NotPanics(t, func() { ts.lastBounds("● Claude Code") })
	ts.focus(&m.ai.endpoint)
	assert.False(t, ts.focused(&m.ai.endpoint), "the endpoint field is hidden")
	ts.focus(&m.ai.model)
	assert.False(t, ts.focused(&m.ai.model), "the model field is hidden")

	ts.clickLabel("○ HTTP endpoint", 0)
	assert.Equal(t, config.AIProviderHTTP, ts.settingsAISaved().Provider)
	assert.Equal(t, "http://localhost:1234/v1", m.ai.endpoint.Text())
	assert.Equal(t, "llama3.2", m.ai.model.Text())
	ts.focus(&m.ai.model)
	assert.True(t, ts.focused(&m.ai.model))
}

func TestSettingsAIEndpointRejected(t *testing.T) {
	ts, m := openSettingsTab(t, tabAppearance, func(c *config.Config) {
		c.AI.BaseURL = "http://localhost:1234/v1"
	})
	m.ai.endpoint.SetText("ftp://x")
	ts.clickLabel("Apply", 0)
	assert.Equal(t, config.DefaultAIBaseURL, m.ai.endpoint.Text())
	assert.Equal(t, config.DefaultAIBaseURL, ts.settingsAISaved().BaseURL)

	// Already the default: the field still has to drop the rejected text.
	m.ai.endpoint.SetText("ftp://x")
	ts.clickLabel("Apply", 0)
	assert.Equal(t, config.DefaultAIBaseURL, m.ai.endpoint.Text())
}

func TestSettingsAIEnterApplies(t *testing.T) {
	ts, m := openSettings(t)
	for _, ed := range []event.Tag{&m.ai.endpoint, &m.ai.model} {
		m.ai.endpoint.SetText(" http://localhost:1234/v1 ")
		m.ai.model.SetText(" qwen ")
		ts.focus(ed)
		ts.press(key.NameReturn, 0)
		ts.frame()
		saved := ts.settingsAISaved()
		assert.Equal(t, "http://localhost:1234/v1", saved.BaseURL)
		assert.Equal(t, "qwen", saved.Model)
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.AI.BaseURL, c.AI.Model = config.DefaultAIBaseURL, "" })
		ts.frame()
	}
}

func TestSettingsAIKeyboard(t *testing.T) {
	ts, m := openSettings(t)
	tabThrough := func(from event.Tag, order ...event.Tag) {
		t.Helper()
		ts.focus(from)
		for i, tag := range order {
			ts.router.MoveFocus(key.FocusForward) // what a window does on Tab
			ts.frame()
			require.True(t, ts.focused(tag), "Tab stop %d", i)
		}
	}
	tabThrough(&m.btnIncFocusRing, &m.ai.btnEnabled,
		&m.ai.providers[0], &m.ai.providers[1], &m.ai.providers[2],
		&m.ai.endpoint, &m.ai.model, &m.ai.btnApply)

	// The fields go away under the focus: it moves to the chosen provider.
	for _, tag := range []event.Tag{&m.ai.endpoint, &m.ai.model, &m.ai.btnApply} {
		ts.focus(tag)
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.AI.Provider = config.AIProviderCodex })
		ts.frame()
		ts.frame()
		assert.True(t, ts.focused(&m.ai.providers[2]))
		ts.ctrl.UpdateConfig(func(c *config.Config) { c.AI.Provider = config.AIProviderHTTP })
		ts.frame()
	}
}

func (ts *testShell) settingsAIShows(text string) bool {
	return slices.ContainsFunc(ts.router.AppendSemantics(nil), func(n input.SemanticNode) bool {
		return n.Desc.Label == text
	})
}

// settingsAIType replaces the text of a field the way a keyboard does.
func (ts *testShell) settingsAIType(ed *widget.Editor, text string) {
	ts.t.Helper()
	ts.focus(ed)
	ts.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: ed.Len()}, Text: text})
	ts.frame()
	ts.frame()
	require.Equal(ts.t, text, ed.Text())
}

func TestSettingsAIUnappliedText(t *testing.T) {
	ts, m := openSettings(t)
	require.False(t, ts.settingsAIShows("Not applied yet."))
	ts.settingsAIType(&m.ai.model, "q")
	ts.settingsAIType(&m.ai.model, "")
	require.False(t, ts.settingsAIShows("Not applied yet."), "back to the stored value")
	ts.settingsAIType(&m.ai.endpoint, "http://localhost:1234/v1")
	ts.settingsAIType(&m.ai.model, "qwen")
	require.True(t, ts.settingsAIShows("Not applied yet."))

	kept := func(after string) {
		t.Helper()
		assert.Equal(t, "http://localhost:1234/v1", m.ai.endpoint.Text(), after)
		assert.Equal(t, "qwen", m.ai.model.Text(), after)
	}
	ts.clickAt(center(ts.lastBounds("OFF")))
	require.True(t, ts.settingsAISaved().Enabled)
	kept("toggle")
	ts.clickLabel("○ Codex", 0)
	ts.clickLabel("○ HTTP endpoint", 0)
	kept("provider")
	m.selectTab(tabColors)
	ts.frame()
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.ReduceMotion = true })
	m.selectTab(tabAppearance)
	ts.frame()
	ts.frame()
	kept("another tab")

	ts.clickLabel("Apply", 0)
	saved := ts.settingsAISaved()
	assert.Equal(t, "http://localhost:1234/v1", saved.BaseURL)
	assert.Equal(t, "qwen", saved.Model)
	assert.False(t, ts.settingsAIShows("Not applied yet."))

	// Closing Settings or resetting the defaults drops what was not applied.
	m.ai.model.SetText("typed")
	m.SetOpen(false)
	m.SetOpen(true)
	ts.frame()
	assert.Equal(t, "qwen", m.ai.model.Text())
	ts.ctrl.UpdateConfig(func(c *config.Config) { *c = config.DefaultConfig() })
	ts.frame()
	m.ai.model.SetText("typed")
	ts.clickLabel("Reset Defaults", 0)
	assert.Empty(t, m.ai.model.Text())
}

func TestSettingsAILockLine(t *testing.T) {
	const env = "Turned off by the AYRA_AI environment variable."
	const project = "Turned off by this project's .ayra.json (disable_ai)."
	ts, _ := openSettings(t)
	require.False(t, ts.settingsAIShows(env))
	ts.ctrl.SetAIPolicy(ai.Policy{Locked: true})
	ts.frame()
	assert.True(t, ts.settingsAIShows(env))
	ts.ctrl.SetAIPolicy(ai.Policy{})

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, workspace.ProjectFileName), []byte(`{"disable_ai": true}`), 0o644))
	ts.ctrl.OpenFolder(dir)
	require.Eventually(t, func() bool { return ts.ctrl.Snapshot().AILock != "" }, 5*time.Second, time.Millisecond)
	ts.frame()
	assert.True(t, ts.settingsAIShows(project))
	assert.False(t, ts.settingsAIShows(env))
}

func TestSettingsAINarrowFields(t *testing.T) {
	ts, m := openSettings(t)
	ts.ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale = 2.5 })
	ts.w, ts.h = 860, 540 // the smallest window
	ts.frame()
	snap := ts.ctrl.Snapshot()
	th := uitheme.ResolveTheme(snap.Config, snap.Theme, uitheme.NewFontRegistry())
	rows := len(m.appearanceRows(th, snap, new(components.Room)))

	// The endpoint row, the model row, Apply and the closing text end the page.
	m.list.Position = layout.Position{First: rows - 4, BeforeEnd: true}
	ts.frame()
	ts.frame()
	var fields []image.Rectangle
	var label image.Rectangle
	for _, n := range ts.router.AppendSemantics(nil) {
		if n.Desc.Class == semantic.Editor {
			fields = append(fields, n.Desc.Bounds)
		}
		if n.Desc.Label == "Model" {
			label = n.Desc.Bounds
		}
	}
	require.Len(t, fields, 2, "the endpoint and model fields")
	require.False(t, label.Empty())
	// A label starts its row and Apply ends one.
	section := ts.lastBounds("Apply").Max.X - label.Min.X
	for _, field := range fields {
		assert.GreaterOrEqual(t, field.Dx()*10, section*6, "a field %d px wide in a %d px row", field.Dx(), section)
	}
}
