package panels

import (
	"asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/components"
	uitheme "asm-ide/internal/ui/theme"
	"fmt"
	"image"
	"slices"

	"github.com/oligo/gvcode"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

func (s *Shell) refreshSyntaxFlavor(asm toolchain.Kind) {
	s.syntaxFlavor = lang.DetectSyntaxFlavor(s.editor.Text(), string(asm))
	s.syntaxAsm = asm
}

func (s *Shell) applyEditorStyle(cfg config.Config) {
	edStyle := s.th.Section(config.SectionEditor)
	s.editor.WithOptions(
		gvcode.WithFont(edStyle.Font),
		gvcode.WithTextSize(edStyle.Size),
		gvcode.WithLineHeight(edStyle.LineHeight, 1.0),
		gvcode.WithTabWidth(cfg.Editor.TabWidth),
		gvcode.WithSoftTab(cfg.Editor.SoftTabs),
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
	)
}

func (s *Shell) rehighlight() {
	raw := lang.TokenizeX86(s.editor.Text())
	tokens := make([]gvsyntax.Token, 0, len(raw))
	for _, t := range raw {
		scope := uitheme.ScopeForToken(t.Kind)
		if scope == "" {
			continue
		}
		tokens = append(tokens, gvsyntax.Token{
			Start: t.Start,
			End:   t.End,
			Scope: scope,
		})
	}
	s.editor.SetSyntaxTokens(tokens...)
	s.applyTutorialHighlightsFromPtr()
}

func (s *Shell) layoutEditorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	s.covGutter.SetLines(snap.CoverageLines)
	s.lstGutter.SetListing(snap.ShowListing, snap.Listing)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var dims layout.Dimensions
			dims, snap = s.layoutTabStrip(gtx, snap)
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutEditorInfoBar(gtx, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if s.findBar == nil || !s.findBar.Open() {
				return layout.Dimensions{}
			}
			dims := s.findBar.Layout(gtx, s.th, s.editor, func() {
				s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
				s.rehighlight()
				s.refreshSyntaxFlavor(snap.Assembler)
				s.findBar.Refresh(s.editor.Text())
				s.applyFindDecorations()
				gtx.Execute(op.InvalidateCmd{})
			})
			if s.findBar.version != s.appliedFindVer || s.cfgVersion != s.appliedFindCfgVer {
				s.applyFindDecorations()
			}
			return dims
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					components.FillRect(gtx, p.EditorBg)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
				func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(4), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						// The status bar is laid out before this pane and gvcode's
						// Layout can drain key events that arrived late, so redraw
						// when the caret moves here or the bar shows a stale Ln/Col.
						line, col := s.editor.CaretPos()
						dims := s.layoutEditorText(gtx)
						s.paintSteadyCaret(gtx)
						s.paintHistoryInlays(gtx, snap, dims.Size)
						s.followPausedLine(gtx, snap)
						s.applyReveal(gtx, snap)
						s.layoutSigHelpOverlay(gtx)
						s.layoutHoverOverlay(gtx)
						if l, c := s.editor.CaretPos(); l != line || c != col {
							gtx.Execute(op.InvalidateCmd{})
						}
						return dims
					})
				},
			)
		}),
	)
}

// layoutEditorText lays out the code editor without the fills gvcode paints over
// each occurrence of the word at the caret or of the selected text, which make
// it unreadable. gvcode adds them while it paints and has no switch for them, so
// a frame that moves the caret is painted again without them
// (docs/tech-debt.md).
func (s *Shell) layoutEditorText(gtx layout.Context) layout.Dimensions {
	rec := op.Record(gtx.Ops)
	dims := s.editor.Layout(gtx, s.th.Shaper)
	call := rec.Stop()
	if s.updateCaretIntelligence() {
		s.editor.ClearDecorations("_word_highlight")
		s.editor.ClearDecorations("_selection_highlight")
		rec = op.Record(gtx.Ops)
		dims = s.editor.Layout(gtx, s.th.Shaper)
		call = rec.Stop()
	}
	call.Add(gtx.Ops)
	return dims
}

// paintSteadyCaret draws a non-blinking caret over gvcode's blinking one when
// accessibility.reduce_motion is on. gvcode has no switch to stop the blink,
// so the overlay repaints the rectangle it draws (docs/tech-debt.md).
func (s *Shell) paintSteadyCaret(gtx layout.Context) {
	if !s.th.ReduceMotion || !gtx.Enabled() || !gtx.Focused(s.editor) || s.editor.Mode() == gvcode.ModeReadOnly {
		return
	}
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: s.th.Palette.Text}.Add(gtx.Ops)
	material := rec.Stop()
	defer op.Offset(image.Pt(s.editor.GutterWidth(), 0)).Push(gtx.Ops).Pop()
	s.editor.TextView().PaintCaret(gtx, material)
}

func (s *Shell) layoutEditorInfoBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	var activeTab app.TabSummary
	hasActive := false
	if idx := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == snap.ActiveTabID }); idx >= 0 {
		activeTab = snap.Tabs[idx]
		hasActive = true
	}

	pathLabel := snap.ActiveRelPath
	if pathLabel == "" {
		if hasActive && activeTab.Title != "" {
			pathLabel = activeTab.Title + " (scratch)"
		} else {
			pathLabel = "scratch"
		}
	}
	showSave := hasActive && !activeTab.Scratch && activeTab.Dirty
	bpLabel := fmt.Sprintf("%d breakpoints", len(snap.Breakpoints))

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionWorkspace, font.SemiBold, pathLabel)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				}
				if hasActive && (activeTab.Deleted || activeTab.Conflict) {
					diskLabel := "changed on disk"
					if activeTab.Deleted {
						diskLabel = "deleted on disk"
					}
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.SemiBold, diskLabel)
							l.Color = p.Warning
							return l.Layout(gtx)
						}),
					)
				}
				if s.activeSyscallLabel != "" {
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Pill(gtx, s.th, config.SectionWorkspace, s.activeSyscallLabel, p.PanelBg, p.Accent)
						}),
					)
				}
				children = append(children,
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionWorkspace, font.Normal, bpLabel)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
				if snap.CoverageCount > 0 {
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButtonWithIcon(gtx, s.th, config.SectionWorkspace, &s.btnClearCov, components.IconCheck, fmt.Sprintf("Clear Cov %d", snap.CoverageCount), p.Accent, false)
						}),
					)
				}
				if len(snap.History) > 0 {
					label := "Inlays: off"
					if snap.ShowInlays {
						label = "Inlays: on"
					}
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnToggleInlays, label, p.Accent, snap.ShowInlays)
						}),
					)
				}
				if showSave {
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnSave, "Save", p.Success, true)
						}),
					)
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		},
	)
}
