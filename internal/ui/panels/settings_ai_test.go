package panels

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"

	"gioui.org/io/event"
	"gioui.org/io/key"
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
