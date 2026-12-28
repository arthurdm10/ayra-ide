package panels

import (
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

// settingsAIControls is the state of the AI Explain section.
type settingsAIControls struct {
	btnEnabled      widget.Clickable
	providers       [len(aiProviders)]widget.Clickable
	endpoint, model widget.Editor
	btnApply        widget.Clickable

	synced                  bool   // false to refill the fields from the config
	syncedBase, syncedModel string // the stored values the fields were filled from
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
			if _, submit := e.(widget.SubmitEvent); submit {
				apply = true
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
	field := func(label string, ed *widget.Editor, hint string) {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, label, func(gtx layout.Context) layout.Dimensions {
				w := min(gtx.Dp(unit.Dp(300)), gtx.Constraints.Max.X)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				return components.TextField(gtx, th, config.SectionConsole, ed, hint)
			})
		})
	}

	if snap.AILock != "" {
		muted("Turned off by " + snap.AILock + ".")
	}
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return m.settingRow(gtx, th, "Provider", func(gtx layout.Context) layout.Dimensions {
			var items [len(aiProviders)]layout.FlexChild
			for i, provider := range aiProviders {
				name := "HTTP endpoint"
				if cli, ok := ai.LookupCLI(provider); ok {
					name = cli.Name
				}
				// The mark tells the chosen one apart without color.
				label, accent, filled := "○ "+name, p.TextMuted, false
				if provider == cfg.Provider {
					label, accent, filled = "● "+name, p.Accent, true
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

	if cli, ok := ai.LookupCLI(cfg.Provider); ok {
		muted(cli.Note)
		muted("Uses the account and default model of the " + cli.Command + " command.")
	} else {
		field("Endpoint (OpenAI-compatible)", &c.endpoint, config.DefaultAIBaseURL)
		field("Model", &c.model, "e.g. llama3.2")
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return m.settingRow(gtx, th, "", func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if c.endpoint.Text() == cfg.BaseURL && c.model.Text() == cfg.Model {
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
