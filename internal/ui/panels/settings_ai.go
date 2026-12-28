package panels

import (
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

// aiProviders is the order of the provider buttons.
var aiProviders = [...]string{config.AIProviderHTTP, config.AIProviderClaude, config.AIProviderCodex}

// aiProviderTexts holds what the section says about each of aiProviders, built
// once so that Layout joins no strings.
var aiProviderTexts = func() (texts [len(aiProviders)]struct{ chosen, other, note, uses string }) {
	for i, provider := range aiProviders {
		t := &texts[i]
		name := "HTTP endpoint"
		if cli, ok := ai.LookupCLI(provider); ok {
			name, t.note = cli.Name, cli.Note
			t.uses = "Uses the account and default model of the " + cli.Command + " command."
		}
		// The mark tells the chosen one apart without color.
		t.chosen, t.other = "● "+name, "○ "+name
	}
	return texts
}()

// settingsAIControls is the state of the AI Explain section.
type settingsAIControls struct {
	btnEnabled      widget.Clickable
	providers       [len(aiProviders)]widget.Clickable
	endpoint, model widget.Editor
	btnApply        widget.Clickable

	synced                  bool   // false to refill the fields from the config
	syncedBase, syncedModel string // the stored values the fields were filled from
	unapplied               bool   // a field differs from its stored value

	lock, lockText string // lockText is the line shown for lock
}

func (c *settingsAIControls) init() {
	c.endpoint.SingleLine, c.endpoint.Submit = true, true
	c.model.SingleLine, c.model.Submit = true, true
}

// handleAIActions applies the section's clicks and reports whether the
// configuration changed.
func (m *SettingsModal) handleAIActions(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) bool {
	c := &m.ai
	updated := false
	update := func(fn func(*config.AIConfig)) {
		ctrl.UpdateConfig(func(cfg *config.Config) { fn(&cfg.AI) })
		updated = true
	}

	// Clicked comes first so that a click on a locked button is not kept.
	if c.btnEnabled.Clicked(gtx) && snap.AILock == "" {
		update(func(a *config.AIConfig) { a.Enabled = !a.Enabled })
	}
	for i, provider := range aiProviders {
		if c.providers[i].Clicked(gtx) {
			update(func(a *config.AIConfig) { a.Provider = provider })
		}
	}

	apply := c.btnApply.Clicked(gtx)
	for _, ed := range []*widget.Editor{&c.endpoint, &c.model} {
		for {
			e, ok := ed.Update(gtx)
			if !ok {
				break
			}
			switch e.(type) {
			case widget.SubmitEvent:
				apply = true
			case widget.ChangeEvent:
				// Compared here because Text copies the buffer.
				cfg := snap.Config.AI
				c.unapplied = c.endpoint.Text() != cfg.BaseURL || c.model.Text() != cfg.Model
			}
		}
	}
	if apply {
		base, model := c.endpoint.Text(), strings.TrimSpace(c.model.Text())
		update(func(a *config.AIConfig) { a.BaseURL, a.Model = base, model })
		// A rejected URL may leave the stored values as they were.
		c.synced = false
	}
	return updated
}

// syncAIFields refills the fields when their stored values change or after
// Apply, keeping unapplied text through other settings changes. It also keeps
// keyboard focus in the section when the provider hides the control that had it.
func (m *SettingsModal) syncAIFields(gtx layout.Context, snap app.StateSnapshot) {
	c, cfg := &m.ai, snap.Config.AI
	if !c.synced || c.syncedBase != cfg.BaseURL || c.syncedModel != cfg.Model {
		c.endpoint.SetText(cfg.BaseURL)
		c.model.SetText(cfg.Model)
		c.synced, c.syncedBase, c.syncedModel = true, cfg.BaseURL, cfg.Model
		c.unapplied = false
	}
	if c.lock != snap.AILock {
		c.lock, c.lockText = snap.AILock, "Turned off by "+snap.AILock+"."
	}
	if cfg.Provider == config.AIProviderHTTP {
		return
	}
	if gtx.Focused(&c.endpoint) || gtx.Focused(&c.model) || gtx.Focused(&c.btnApply) {
		for i, provider := range aiProviders {
			if provider == cfg.Provider {
				gtx.Execute(key.FocusCmd{Tag: &c.providers[i]})
			}
		}
	}
}

func (m *SettingsModal) aiRows(th *uitheme.ResolvedTheme, snap app.StateSnapshot) []layout.Widget {
	c, p, cfg := &m.ai, th.Palette, snap.Config.AI
	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return m.sectionHeading(gtx, th, "AI EXPLAIN (OPTIONAL)")
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "AI Explain", func(gtx layout.Context) layout.Dimensions {
				label, accent, filled := "OFF", p.TextMuted, false
				switch {
				case snap.AILock != "":
					label, accent = "LOCKED", p.Warning
				case cfg.Enabled:
					label, accent, filled = "ON", p.Success, true
				}
				return components.CompactButton(gtx, th, config.SectionMenu, &c.btnEnabled, label, accent, filled)
			})
		},
	}
	muted := func(text string) {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionMenu, font.Normal, text)
				l.Color = p.TextMuted
				return l.Layout(gtx)
			})
		})
	}
	// The label sits above its field, which leaves the field the whole row at
	// any UI scale.
	field := func(label string, ed *widget.Editor, hint string) {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionMenu, font.SemiBold, label)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.TextField(gtx, th, config.SectionConsole, ed, hint)
					}),
				)
			})
		})
	}

	if snap.AILock != "" {
		muted(c.lockText)
	}
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return m.settingRow(gtx, th, "Provider", func(gtx layout.Context) layout.Dimensions {
			var items [len(aiProviders)]layout.FlexChild
			for i, provider := range aiProviders {
				label, accent, filled := aiProviderTexts[i].other, p.TextMuted, false
				if provider == cfg.Provider {
					label, accent, filled = aiProviderTexts[i].chosen, p.Accent, true
				}
				items[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &c.providers[i], label, accent, filled)
					})
				})
			}
			// A column, which still fits a narrow dialog at a large UI scale.
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx, items[:]...)
		})
	})

	if i := slices.Index(aiProviders[:], cfg.Provider); i >= 0 && cfg.Provider != config.AIProviderHTTP {
		muted(aiProviderTexts[i].note)
		muted(aiProviderTexts[i].uses)
	} else {
		field("Endpoint (OpenAI-compatible)", &c.endpoint, config.DefaultAIBaseURL)
		field("Model", &c.model, "e.g. llama3.2")
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !c.unapplied {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionMenu, font.Normal, "Not applied yet.")
							l.Color = p.TextMuted
							return l.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &c.btnApply, "Apply", p.Success, true)
					}),
				)
			})
		})
	}
	muted("Off by default. Explain always shows the text before sending it. A key, if the endpoint needs one, comes from the AYRA_AI_API_KEY environment variable.")
	return rows
}
