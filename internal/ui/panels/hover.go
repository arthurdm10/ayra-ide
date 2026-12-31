package panels

import (
	"cmp"
	"fmt"
	"image"
	"iter"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/textview"
)

func (s *Shell) handleHoverEvent(ev gvcode.HoverEvent, snap app.StateSnapshot) {
	if ev.IsCancel {
		s.hoverActive = false
		return
	}
	text := s.sourceText()
	runeOff := ev.Pos.Runes
	if runeOff <= 0 && ev.Pos.Line > 0 {
		runeOff = lineColToRuneOff(text, ev.Pos.Line+1, ev.Pos.Column+1)
	}

	var liveRegs map[string]lang.LiveRegister
	if snap.DebugState == app.DebugStopped && len(snap.Debug.Registers) > 0 {
		liveRegs = make(map[string]lang.LiveRegister, len(snap.Debug.Registers))
		for _, r := range snap.Debug.Registers {
			liveRegs[strings.ToLower(r.Name)] = lang.LiveRegister{
				Value:     r.Value,
				PrevValue: r.PrevValue,
				Changed:   r.Changed,
				PointsAt:  r.PointerText(),
			}
		}
	}

	var idx *lang.WorkspaceIndex
	symLookup := func(name string) (kind, location, comment, lineText string, ok bool) {
		if idx == nil {
			idx = s.ctrl.WorkspaceIndex()
		}
		sym, found := idx.LookupSymbol(s.loadedTabID, name)
		if !found {
			return "", "", "", "", false
		}
		return sym.Kind.String(), fmt.Sprintf("%s:%d", sym.DocID, sym.Line), sym.Comment, sym.LineText, true
	}

	doc, ok := lang.HoverAt(text, runeOff, s.syntaxFlavor, string(s.syntaxAsm), liveRegs, symLookup)
	if !ok {
		s.hoverActive = false
		return
	}
	s.hoverActive = true
	s.hoverDoc = doc
	s.hoverPos = ev.PixelOff
}

func (s *Shell) clearHover() {
	s.hoverActive = false
}

// updateCaretIntelligence refreshes what depends on the caret: the syscall
// label, the outlined occurrences and the signature help.
func (s *Shell) updateCaretIntelligence() {
	text := s.sourceText()
	s.syscallHints = s.syscallCache.Update(text, s.syntaxFlavor, string(s.syntaxAsm))

	line0, _ := s.editor.CaretPos()
	if h, ok := lang.SyscallHintAtLine(s.syscallHints, line0+1); ok {
		s.activeSyscallLabel = fmt.Sprintf("syscall %d → %s", h.Spec.Number, h.Spec.ShortLabel)
	} else {
		s.activeSyscallLabel = ""
	}

	caretStart, caretEnd := s.editor.Selection()
	if caretStart != s.lastCaretStart || caretEnd != s.lastCaretEnd || text != s.lastCaretText {
		s.lastCaretStart = caretStart
		s.lastCaretEnd = caretEnd
		s.lastCaretText = text
		s.sigHelpDismissed = false
		s.markOccurrences(text, caretStart, caretEnd)
		// Not on every frame: it compares and looks through the source.
		before := s.beforeCaret(caretStart)
		s.sigHelp, s.sigHelpFound = lang.SignatureHelp(before.text, utf8.RuneCountInString(before.text), s.syntaxFlavor, string(s.syntaxAsm))
	}

	if s.sigHelpDismissed || (s.completion != nil && s.completion.IsActive()) {
		s.sigHelpActive = false
		return
	}
	s.sigHelpActive = s.sigHelpFound
}

// sourceTokens returns TokenizeX86's tokens of text as the selected assembler
// reads it. The last answer is kept, so that a caret move reuses what
// rehighlight worked out, while a text or assembler that differs in any way is
// read again.
func (s *Shell) sourceTokens(text string) []lang.Token {
	if text != s.tokensText || s.syntaxAsm != s.tokensAsm {
		s.tokens = s.tokenCache.Update(text, string(s.syntaxAsm))
		s.tokensText, s.tokensAsm = text, s.syntaxAsm
	}
	return s.tokens
}

// caretText is what stands before a caret, from the last place on from which the
// source reads the same on its own as from its top.
type caretText struct {
	text   string
	line   string // the part of text that is in the caret's line
	lineNo int    // of the caret, from 0
	runes  int    // offset of the caret in the source
}

// beforeCaret returns the text before the rune offset caret, which it limits to
// the source. Completion calls it before rehighlight has seen the last key.
func (s *Shell) beforeCaret(caret int) caretText {
	src := s.sourceText()
	s.sourceTokens(src) // brings the cache up to date
	start, runes := s.tokenCache.StatementStart(caret)
	end := start
	for ; runes < caret && end < len(src); runes++ {
		_, size := utf8.DecodeRuneInString(src[end:])
		end += size
	}
	lineStart := strings.LastIndexByte(src[:end], '\n') + 1
	return caretText{
		text:   src[start:end],
		line:   src[lineStart:end],
		lineNo: strings.Count(src[:lineStart], "\n"),
		runes:  runes,
	}
}

// occurrences are the other places that what is at the caret is used. All are
// kept, and only those on screen are painted: a word can be on every line.
type occurrences struct {
	uses     [][2]int // rune offsets, in order
	register bool     // the uses of a register family
	textLen  int      // runes of the text that uses are offsets into
	regions  []textview.Region
}

// markOccurrences finds the other places the selected text, the register family
// or the word at the caret occurs. paintOccurrences outlines them.
func (s *Shell) markOccurrences(text string, caretStart, caretEnd int) {
	s.regHighlightFamily = ""
	s.regHighlightCount = 0
	tv := s.editor.TextView()
	o := &s.occurrences
	o.uses, o.register, o.textLen = o.uses[:0], false, s.editor.Len()
	if caretStart != caretEnd {
		o.uses = slices.DeleteFunc(tv.FindAllTextOccurrences(caretStart, caretEnd), func(at [2]int) bool {
			return at[0] == min(caretStart, caretEnd)
		})
	} else if fam, spans := lang.RegisterOccurrences(text, s.sourceTokens(text), caretStart); fam != "" {
		for _, sp := range spans {
			o.uses = append(o.uses, [2]int{sp.Start, sp.End})
		}
		o.register = true
		s.regHighlightFamily = fam
		s.regHighlightCount = len(spans)
	} else {
		start, end := tv.WordBoundariesAt(caretStart, false)
		o.uses = tv.FindAllWordOccurrences(start, end, false)
	}
}

// visibleUses yields the uses in the lines on screen, folded lines not among
// them. The gutters' list of lines will not do: it goes by baselines, and so
// leaves out a line that the top or the bottom cuts off.
func (s *Shell) visibleUses() iter.Seq[[2]int] {
	return func(yield func([2]int) bool) {
		tv := s.editor.TextView()
		view, margin := tv.Viewport(), tv.GetLineHeight().Ceil()
		lines := tv.TextLayout().Paragraphs
		first := sort.Search(len(lines), func(i int) bool { return lines[i].EndY >= view.Min.Y-margin })
		uses := s.occurrences.uses
		for _, line := range lines[first:] {
			if line.StartY > view.Max.Y+margin {
				return
			}
			if line.Hidden {
				continue
			}
			i, _ := slices.BinarySearchFunc(uses, line.RuneOff+1, func(at [2]int, off int) int { return cmp.Compare(at[1], off) })
			for uses = uses[i:]; len(uses) > 0 && uses[0][0] < line.RuneOff+line.Runes; uses = uses[1:] {
				if !yield(uses[0]) {
					return
				}
			}
		}
	}
}

// paintOccurrences outlines the uses on screen, as gvcode draws the border of a
// decoration. A fill would look like the selection. It runs right after
// Editor.Layout, in the editor's coordinates. It is not left to decorations,
// which cost as much to add and remove off screen as on it. The completion list
// is part of the editor, so while it is open nothing is painted over it.
func (s *Shell) paintOccurrences(gtx layout.Context, size image.Point) {
	o := &s.occurrences
	if s.completion.IsActive() {
		return
	}
	// Layout applies input that arrived late, after the uses were found.
	if a, b := s.editor.Selection(); a != s.lastCaretStart || b != s.lastCaretEnd || s.editor.Len() != o.textLen {
		return
	}
	gutterW := s.editor.GutterWidth()
	if len(o.uses) == 0 || size.X <= gutterW {
		return
	}
	border := s.th.Palette.TextMuted
	if o.register {
		border = s.th.Palette.Register
	}
	defer clip.Rect(image.Rect(gutterW, 0, size.X, size.Y)).Push(gtx.Ops).Pop()
	defer op.Offset(image.Pt(gutterW, 0)).Push(gtx.Ops).Pop()
	tv := s.editor.TextView()
	lineHeight := tv.GetLineHeight().Ceil()
	width := gtx.Dp(unit.Dp(1))
	// The caret is painted already, so the outlines leave its place free.
	var caret image.Rectangle
	if gtx.Focused(s.editor) {
		pos, ascent, descent := tv.CaretInfo()
		half := gtx.Dp(tv.CaretWidth)
		caret = image.Rect(pos.X-half, pos.Y-ascent, pos.X+half, pos.Y+descent)
	}
	stroke := func(r image.Rectangle) {
		paint.FillShape(gtx.Ops, border, clip.Stroke{Path: clip.Rect(r).Path(), Width: float32(width)}.Op())
	}
	for at := range s.visibleUses() {
		o.regions = tv.Regions(at[0], at[1], o.regions)
		for _, region := range o.regions {
			r := region.Bounds
			if leading := lineHeight - r.Dy(); leading > 0 { // the whole line, as gvcode does
				above := (leading + 1) / 2
				r.Min.Y -= above
				r.Max.Y += leading - above
			}
			area := r.Inset(-width) // where the stroke paints
			if !area.Overlaps(caret) {
				stroke(r)
				continue
			}
			for _, side := range [2]image.Rectangle{
				{Min: area.Min, Max: image.Pt(caret.Min.X, area.Max.Y)},
				{Min: image.Pt(caret.Max.X, area.Min.Y), Max: area.Max},
			} {
				if !side.Empty() {
					part := clip.Rect(side).Push(gtx.Ops)
					stroke(r)
					part.Pop()
				}
			}
		}
	}
}

func (s *Shell) layoutHoverOverlay(gtx layout.Context) {
	if !s.hoverActive {
		return
	}
	p := s.th.Palette
	doc := s.hoverDoc
	pos := s.hoverPos.Add(image.Point{X: gtx.Dp(unit.Dp(8)), Y: gtx.Dp(unit.Dp(20))})
	if s.gutterTip.shown {
		pos.Y = s.hoverPos.Y // already below its line
	}

	s.editor.PaintOverlay(gtx, pos, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		// No wider than the text, where gvcode cuts it off.
		textWidth := max(gtx.Constraints.Max.X-s.editor.GutterWidth()-gtx.Dp(unit.Dp(8)), 0)
		gtx.Constraints.Max.X = min(textWidth, gtx.Dp(unit.Dp(460)))
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(unit.Dp(320)))
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				r := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(unit.Dp(4)))
				paint.FillShape(gtx.Ops, p.PanelBg, r.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, p.Border, clip.Stroke{Path: r.Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					var rows []layout.FlexChild
					header := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionEditor, font.Bold, doc.Title)
							l.Color = p.Mnemonic
							return l.Layout(gtx)
						}),
					}
					for _, b := range doc.Badges {
						badge := b
						bg := p.Accent
						switch badge {
						case "UNUSUAL", "RING 0":
							bg = p.Warning
						case "CHANGED":
							bg = p.RegChanged
						}
						header = append(header,
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, s.th, config.SectionWorkspace, badge, p.Bg, bg)
							}),
						)
					}
					if doc.Title != "" { // a card of the gutter has only a summary
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, header...)
						}))
					}
					if doc.Subtitle != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.Normal, doc.Subtitle)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}))
					}
					if doc.LiveValue != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionEditor, font.SemiBold, "Live: "+doc.LiveValue)
							l.Color = p.Success
							return l.Layout(gtx)
						}))
					}
					if doc.SyscallHint != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.SemiBold, "Syscall: "+doc.SyscallHint)
							l.Color = p.Warning
							return l.Layout(gtx)
						}))
					}
					if doc.Summary != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.Normal, doc.Summary)
							l.Color = p.Text
							return l.Layout(gtx)
						}))
					}
					if len(doc.Forms) > 0 {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionEditor, font.Normal, strings.Join(doc.Forms[:min(len(doc.Forms), 4)], "\n"))
							l.Color = p.Register
							return l.Layout(gtx)
						}))
					}
					if doc.Flags != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.Normal, "Flags: "+doc.Flags)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}))
					}
					if doc.DocURL != "" {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := s.th.Label(config.SectionWorkspace, font.Normal, doc.DocURL)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				})
			},
		)
	})
}

// layoutSigHelpOverlay draws the signature hint clear of the caret's line, above
// it or, without room there, below it. It runs right after Editor.Layout and
// returns where it drew, in the editor's coordinates. That is empty without a
// hint, and while the caret's line is scrolled out of view.
func (s *Shell) layoutSigHelpOverlay(gtx layout.Context) image.Rectangle {
	if !s.sigHelpActive || s.hoverActive {
		return image.Rectangle{}
	}
	p := s.th.Palette
	sh := s.sigHelp
	view := gtx.Constraints.Max
	tv := s.editor.TextView()
	caret, ascent, descent := tv.CaretInfo() // on the baseline
	leading := max(tv.GetLineHeight().Ceil()-ascent-descent, 0)
	lineTop := caret.Y - ascent - (leading+1)/2 // the line, as gvcode paints it
	lineBottom := caret.Y + descent + leading/2
	if lineBottom <= 0 || lineTop >= view.Y {
		return image.Rectangle{}
	}

	// Recorded first, as its height decides where it goes. PaintOverlay is not
	// used: it shifts what it is given and casts a shadow back over the line.
	macro := op.Record(gtx.Ops)
	dims := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(520)))
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				r := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(unit.Dp(4)))
				paint.FillShape(gtx.Ops, p.PanelBg, r.Op(gtx.Ops))
				paint.FillShape(gtx.Ops, p.Accent, clip.Stroke{Path: r.Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					label := fmt.Sprintf("%s  [arg %d]", sh.Forms[0], sh.ActiveParam+1)
					l := s.th.Label(config.SectionEditor, font.SemiBold, label)
					l.Color = p.Text
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			},
		)
	}(gtx)
	call := macro.Stop()

	gap := gtx.Dp(unit.Dp(2)) // keeps the border off the line
	pos := image.Pt(max(min(s.editor.GutterWidth()+caret.X, view.X-dims.Size.X), 0), lineTop-gap-dims.Size.Y)
	if pos.Y < 0 {
		pos.Y = lineBottom + gap
	}
	defer clip.Rect(image.Rectangle{Max: view}).Push(gtx.Ops).Pop()
	defer op.Offset(pos).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return image.Rectangle{Min: pos, Max: pos.Add(dims.Size)}
}

func lineColToRuneOff(src string, line1, col1 int) int {
	if line1 <= 1 && col1 <= 1 {
		return 0
	}
	curLine := 1
	curCol := 1
	runeOff := 0
	for _, r := range src {
		if curLine == line1 && curCol == col1 {
			return runeOff
		}
		if r == '\n' {
			curLine++
			curCol = 1
		} else {
			curCol++
		}
		runeOff++
	}
	return runeOff
}
