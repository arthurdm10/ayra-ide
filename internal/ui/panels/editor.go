package panels

import (
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"image"
	"slices"
	"strings"

	"github.com/oligo/gvcode"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// refreshSyntaxFlavor adopts asm and the text as it is now. Call it before
// rehighlight, which reads the text as asm does.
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
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
	)
	s.applyIndent(s.editor.Text(), cfg.Editor)
}

// applyIndent sets what Tab inserts and how wide a tab is for text, which the
// editor holds. Call it after SetText, which guesses both from the text alone.
func (s *Shell) applyIndent(text string, cfg config.EditorConfig) {
	soft, width := editorIndent(text, cfg)
	s.editor.WithOptions(gvcode.WithSoftTab(soft), gvcode.WithTabWidth(width))
}

// editorIndent returns whether Tab inserts spaces in text and how wide an
// indentation level is: as the text's own indent has it, so that Tab goes on
// with that, or as configured where it has none. A tab character is as wide as
// that level: as configured, except in text indented with spaces.
func editorIndent(text string, cfg config.EditorConfig) (soft bool, width int) {
	indent, _, size := gvcode.GuessIndentation(text)
	switch {
	case indent == gvcode.Spaces:
		return true, size
	case strings.HasPrefix(text, "\t") || strings.Contains(text, "\n\t"):
		return false, cfg.TabWidth
	}
	return cfg.SoftTabs, cfg.TabWidth
}

// rewrite is what the last rewriteText replaced.
type rewrite struct {
	before string
	caret  int
}

// rewriteText makes content the editor's text as one edit, so that one undo
// brings the old text back; SetText would drop the undo history. It reports
// whether the text differed.
func (s *Shell) rewriteText(content string) bool {
	before, after := s.editor.Text(), gvcode.StripLineEnding(content)
	if before == after {
		return false
	}
	old, text := []rune(before), []rune(after)
	caret, _ := s.editor.Selection()
	s.lastRewrite = rewrite{before: before, caret: caret}

	// One replacement of all that lies between the first and last difference:
	// the editor lays out the whole text again for each.
	start, end := 0, 0
	for start < min(len(old), len(text)) && old[start] == text[start] {
		start++
	}
	for end < min(len(old), len(text))-start && old[len(old)-1-end] == text[len(text)-1-end] {
		end++
	}
	// The editor adds a lone insertion to the typing before it, so that one undo
	// takes both back, and does not select it on undo, which restoreCaret looks
	// for. Replacing one character more by itself makes the edit one that both
	// removes and adds.
	if (start == len(old)-end && len(old) > 0) || (start == len(text)-end && len(text) > 0) {
		if start > 0 {
			start--
		} else {
			end--
		}
	}
	s.editor.ReplaceAll([]gvcode.TextRange{{Start: start, End: len(old) - end}}, string(text[start:len(text)-end]))
	caret = caretAfterRewrite(old, text, caret)
	s.editor.SetCaret(caret, caret)
	return true
}

// restoreCaret puts the caret back after a change that left the editor with
// text, if that was an undo of the last rewrite. The editor then selects all that
// the undo brought back, and the next key typed would replace it.
func (s *Shell) restoreCaret(text string) {
	if s.editor.SelectionLen() > 0 && text == s.lastRewrite.before {
		s.editor.SetCaret(s.lastRewrite.caret, s.lastRewrite.caret)
	}
}

// caretAfterRewrite returns the place in text that caret had in old: on the same
// line, after as many characters other than spaces. Formatting changes only
// spaces, and renaming keeps the lines.
func caretAfterRewrite(old, text []rune, caret int) int {
	line, chars := 0, 0
	for _, r := range old[:min(caret, len(old))] {
		switch r {
		case '\n':
			line, chars = line+1, 0
		case ' ', '\t':
		default:
			chars++
		}
	}
	i := 0
	for ; line > 0 && i < len(text); i++ {
		if text[i] == '\n' {
			line--
		}
	}
	for ; i < len(text) && text[i] != '\n'; i++ {
		if text[i] == ' ' || text[i] == '\t' {
			continue
		}
		if chars == 0 {
			break
		}
		chars--
	}
	return i
}

func (s *Shell) rehighlight() {
	s.syntaxTokens = s.syntaxTokens[:0]
	for _, t := range lang.TokenizeX86(s.editor.Text(), string(s.syntaxAsm)) {
		scope := uitheme.ScopeForToken(t.Kind)
		if scope == "" {
			continue
		}
		s.syntaxTokens = append(s.syntaxTokens, gvsyntax.Token{
			Start: t.Start,
			End:   t.End,
			Scope: scope,
		})
	}
	s.editor.SetSyntaxTokens(s.syntaxTokens...)
	s.refreshFolds()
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
				s.refreshSyntaxFlavor(snap.Assembler)
				s.rehighlight()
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
						// A click on a fold arrow also arrives in Layout, too late for
						// syncFolds.
						s.syncFolds(gtx, snap)
						line, col := s.editor.CaretPos()
						dims := s.layoutEditorText(gtx)
						s.paintSteadyCaret(gtx)
						s.paintFoldLabels(gtx, snap, dims.Size)
						s.paintHistoryInlays(gtx, snap, dims.Size)
						s.followPausedLine(gtx, snap)
						s.applyReveal(gtx, snap)
						s.layoutSigHelpOverlay(gtx)
						s.layoutHoverOverlay(gtx)
						if l, c := s.editor.CaretPos(); l != line || c != col || s.folds.gutter.clicked > 0 {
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
	s.holdTab = true // until the input queued at this text is applied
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
			pathLabel = s.keyLabel("No file open. New tab", app.CmdTabNew) + s.keyLabel(" or open a file", app.CmdOpenFile)
		}
	}
	showSave := hasActive && !activeTab.Scratch && activeTab.Dirty
	bpLabel := fmt.Sprintf("%d breakpoints", len(snap.Breakpoints))
	if len(snap.Breakpoints) == 1 {
		bpLabel = "1 breakpoint"
	}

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
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
				if snap.CoverageCount > 0 {
					children = append(children,
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButtonWithIcon(gtx, s.th, config.SectionWorkspace, &s.btnClearCov, components.IconCheck, fmt.Sprintf("Clear Coverage (%d)", snap.CoverageCount), p.Accent, false)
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
