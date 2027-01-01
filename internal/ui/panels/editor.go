package panels

import (
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"hash/maphash"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/oligo/gvcode"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// refreshSyntaxFlavor adopts asm and the text as it is now. Call it before
// rehighlight, which reads the text as asm does.
func (s *Shell) refreshSyntaxFlavor(asm toolchain.Kind) {
	s.syntaxAsm = asm // sourceTokens reads as it does
	text := s.sourceText()
	s.syntaxFlavor = lang.SyntaxFlavorOfTokens(s.sourceTokens(text), text, string(asm))
	raw := "" // the quotes inside which a backslash is an ordinary character
	if asm == toolchain.KindNASM {
		raw = `'"`
	}
	s.editor.WithOptions(gvcode.WithRawQuotes(raw))
}

func (s *Shell) applyEditorStyle(cfg config.Config) {
	edStyle := s.th.Section(config.SectionEditor)
	s.editor.WithOptions(
		gvcode.WithFont(edStyle.Font),
		gvcode.WithTextSize(edStyle.Size),
		gvcode.WithLineHeight(edStyle.LineHeight, 1.0),
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
		gvcode.WithCaretBlink(!s.th.ReduceMotion),
	)
	s.applyIndent(s.sourceText(), cfg.Editor)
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

// rewrite is what one rewriteText replaced.
type rewrite struct {
	before uint64 // rewriteHash of the text
	caret  int
}

var rewriteSeed = maphash.MakeSeed()

func rewriteHash(text string) uint64 { return maphash.String(rewriteSeed, text) }

// rewriteText makes content the editor's text as one edit, so that one undo
// brings the old text back; SetText would drop the undo history. It reports
// whether the text differed.
func (s *Shell) rewriteText(content string) bool {
	before, after := s.sourceText(), gvcode.StripLineEnding(content)
	if before == after {
		return false
	}
	old, text := []rune(before), []rune(after)
	caret, _ := s.editor.Selection()
	s.rewrites = append(s.rewrites, rewrite{before: rewriteHash(before), caret: caret})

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
// text, if that was an undo of a rewrite. The editor then selects all that the
// undo brought back, and the next key typed would replace it.
func (s *Shell) restoreCaret(text string) {
	if s.editor.SelectionLen() == 0 || len(s.rewrites) == 0 {
		return
	}
	hash := rewriteHash(text)
	for _, r := range slices.Backward(s.rewrites) {
		if r.before == hash {
			s.editor.SetCaret(r.caret, r.caret)
			return
		}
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
	text := s.sourceText()
	tokens := s.sourceTokens(text)
	if s.concealingAnchors {
		s.syntaxTokens = appendConcealedTokens(s.syntaxTokens[:0], text, tokens)
	} else {
		s.syntaxTokens = appendSyntaxTokens(s.syntaxTokens[:0], tokens)
	}
	s.editor.SetSyntaxTokens(s.syntaxTokens...)
	s.refreshFolds()
	s.applyTutorialHighlightsFromPtr()
}

// appendSyntaxTokens appends the styled tokens to dst. It runs over the whole
// source at every edit, so lesson-only work belongs in appendConcealedTokens.
func appendSyntaxTokens(dst []gvsyntax.Token, tokens []lang.Token) []gvsyntax.Token {
	for _, t := range tokens {
		if scope := uitheme.ScopeForToken(t.Kind); scope != "" {
			dst = append(dst, gvsyntax.Token{Start: t.Start, End: t.End, Scope: scope})
		}
	}
	return dst
}

// appendConcealedTokens is appendSyntaxTokens with the @anchors in comments hidden.
func appendConcealedTokens(dst []gvsyntax.Token, text string, tokens []lang.Token) []gvsyntax.Token {
	byteOff, runeOff := 0, 0
	for i, t := range tokens {
		if t.Kind != lang.TokenComment {
			dst = appendSyntaxTokens(dst, tokens[i:i+1])
			continue
		}
		for runeOff < t.Start && byteOff < len(text) {
			_, sz := utf8.DecodeRuneInString(text[byteOff:])
			byteOff += sz
			runeOff++
		}
		endByte, endRune := byteOff, runeOff
		for endRune < t.End && endByte < len(text) {
			_, sz := utf8.DecodeRuneInString(text[endByte:])
			endByte += sz
			endRune++
		}
		dst = appendCommentTokens(dst, text[byteOff:endByte], t.Start, true)
		byteOff, runeOff = endByte, endRune
	}
	return dst
}

func (s *Shell) layoutEditorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	s.covGutter.SetLines(snap.CoverageLines)
	s.lstGutter.SetListing(snap.ShowListing, snap.Listing, snap.ListingBytes, snap.ListingOld)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var dims layout.Dimensions
			dims, snap = s.layoutEditorHeaderRow(gtx, snap)
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if s.findBar == nil || !s.findBar.Open() {
				return layout.Dimensions{}
			}
			dims := s.findBar.Layout(gtx, s.th, s.editor, func() { s.applyFindEdit(gtx, snap.Assembler) })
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
					const left = unit.Dp(4)
					inset := layout.Inset{Top: unit.Dp(6), Bottom: editorScrollbarWidth, Left: left, Right: editorScrollbarWidth}
					dims := inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						// The status bar is laid out before this pane and gvcode's
						// Layout can drain key events that arrived late, so redraw
						// when the caret moves here, or the bar shows a stale Ln/Col and
						// the text the marks of the word that was at the caret.
						s.syncFolds(gtx, snap)
						s.updateCaretIntelligence() // marks what this frame paints
						start, end := s.editor.Selection()
						s.moveEditorFocus(gtx)
						area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
						event.Op(gtx.Ops, &s.gutterTip)
						dims := s.editor.Layout(gtx, s.th.Shaper)
						area.Pop()
						s.holdTab = true // until the input queued at this text is applied
						s.paintOccurrences(gtx, dims.Size)
						s.paintFoldLabels(gtx, snap, dims.Size)
						s.paintHistoryInlays(gtx, snap, dims.Size)
						s.followPausedLine(gtx, snap)
						s.applyReveal(gtx, snap)
						s.updateGutterTip(gtx)
						s.layoutSigHelpOverlay(gtx)
						s.layoutHoverOverlay(gtx)
						if a, b := s.editor.Selection(); a != start || b != end {
							gtx.Execute(op.InvalidateCmd{})
						}
						return dims
					})
					if len(snap.Tabs) == 0 {
						hint := s.keyLabel("No file open. New tab", app.CmdTabNew) + s.keyLabel(" or open a file", app.CmdOpenFile)
						layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.Normal, hint)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						})
					}
					s.layoutEditorScrollbars(gtx, gtx.Dp(left)+s.editor.GutterWidth())
					return dims
				},
			)
		}),
	)
}

// layoutEditorHeaderRow draws the tab strip with right-aligned status and
// action controls merged onto the same row, eliminating the duplicate filename
// sub-bar.
func (s *Shell) layoutEditorHeaderRow(gtx layout.Context, snap app.StateSnapshot) (layout.Dimensions, app.StateSnapshot) {
	p := s.th.Palette
	dims := layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					var d layout.Dimensions
					d, snap = s.layoutTabStrip(gtx, snap)
					return d
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutEditorTabControls(gtx, snap)
				}),
			)
		},
	)
	return dims, snap
}

func (s *Shell) layoutEditorTabControls(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette

	var activeTab app.TabSummary
	hasActive := false
	if idx := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == snap.ActiveTabID }); idx >= 0 {
		activeTab = snap.Tabs[idx]
		hasActive = true
	}

	showDisk := hasActive && (activeTab.Deleted || activeTab.Conflict)
	showSyscall := s.activeSyscallLabel != ""
	showBP := len(snap.Breakpoints) > 0
	// The closures below reach the heap, and would take all of snap with them.
	covCount, inlaysOn := snap.CoverageCount, snap.ShowInlays
	showCov := covCount > 0
	showInlays := len(snap.History) > 0
	showAnchors := s.tutorialPtr != nil && s.tutorialPtr.Active != nil
	showSave := hasActive && !activeTab.Scratch && activeTab.Dirty
	if !showDisk && !showSyscall && !showBP && !showCov && !showInlays && !showAnchors && !showSave {
		return layout.Dimensions{}
	}

	var buf [14]layout.FlexChild
	children := buf[:0]
	add := func(child layout.FlexChild) {
		if len(children) > 0 {
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout))
		}
		children = append(children, child)
	}

	if showDisk {
		diskLabel := "changed on disk"
		if activeTab.Deleted {
			diskLabel = "deleted on disk"
		}
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionWorkspace, font.SemiBold, diskLabel)
			l.Color = p.Warning
			l.MaxLines = 1
			return l.Layout(gtx)
		}))
	}
	if showSyscall {
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Pill(gtx, s.th, config.SectionWorkspace, s.activeSyscallLabel, p.PanelBg, p.Accent)
		}))
	}
	if showBP {
		bpLabel := "1 breakpoint"
		if len(snap.Breakpoints) != 1 {
			bpLabel = fmt.Sprintf("%d breakpoints", len(snap.Breakpoints))
		}
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionWorkspace, font.Normal, bpLabel)
			l.Color = p.TextMuted
			l.MaxLines = 1
			return l.Layout(gtx)
		}))
	}
	if showCov {
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButtonWithIcon(gtx, s.th, config.SectionWorkspace, &s.btnClearCov, components.IconCheck, fmt.Sprintf("Clear Coverage (%d)", covCount), p.Accent, false)
		}))
	}
	if showInlays {
		label := "Inlays: off"
		if inlaysOn {
			label = "Inlays: on"
		}
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnToggleInlays, label, p.Accent, inlaysOn)
		}))
	}
	if showAnchors {
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnToggleAnchors, "@anchors", p.Accent, s.showTutorialAnchors)
		}))
	}
	if showSave {
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, s.th, config.SectionWorkspace, &s.btnSave, "Save", p.Success, true)
		}))
	}

	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}
