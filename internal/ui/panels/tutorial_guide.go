package panels

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/layout"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
)

const tutorialDecorationSource = "asm-tutorial"

// learnLayout tracks saved split ratios and user overrides while a lesson is active.
type learnLayout struct {
	active         bool
	savedExplorer  float32 // before Learn widened the sidebar, 0 if it did not
	wideExplorer   float32
	savedEditor    float32
	editorFitted   bool // savedEditor is the default place, which follows the window
	savedInspector float32
	editorDragged  bool
	inspDragged    bool
	lastTarget     string
}

func (s *Shell) syncLearnLayout(snap app.StateSnapshot) {
	ll := &s.learnLayout
	if ll.savedExplorer != 0 && s.explorer.activeTab != explorerTabLearn {
		// A ratio other than the one Learn set is one the user dragged.
		if s.explorerSplit.Ratio == ll.wideExplorer {
			s.explorerSplit.Ratio = ll.savedExplorer
		}
		ll.savedExplorer = 0
	}
	tut := s.shownTutorial(snap)
	active := tut != nil && tut.Active != nil
	if active && !ll.active {
		ll.active = true
		ll.savedEditor = s.editorSplit.Ratio
		ll.editorFitted = s.editorSplit.Ratio == s.editorFit.ratio
		ll.savedInspector = s.inspectorSplit.Ratio
		ll.editorDragged = false
		ll.inspDragged = false
		ll.lastTarget = ""
	}
	if ll.active && ll.editorFitted {
		ll.savedEditor = s.editorFit.ratio
	}
	if active {
		target := tut.Active.FocusTarget
		if target != ll.lastTarget {
			ll.lastTarget = target
			if id, _, ok := tutorialCalloutTarget(tut); ok && (id == panelRegisters || id == panelInspector) {
				s.inspectorHidden = false
			}
			if !ll.editorDragged {
				switch target {
				case "registers", "stack", "memory", "simd", "watch", "trace":
					s.editorSplit.Ratio = max(ll.savedEditor, 0.62)
				default:
					s.editorSplit.Ratio = max(ll.savedEditor, 0.72)
				}
			}
			if !ll.inspDragged && !s.regSplit.dragged {
				if target == "registers" {
					s.inspectorSplit.Ratio = 0.72
					s.regSplit.base = 0.72
				} else {
					s.inspectorSplit.Ratio = ll.savedInspector
					s.regSplit.base = ll.savedInspector
				}
			}
		}
		return
	}
	if !ll.active {
		return
	}
	if !ll.editorDragged {
		s.editorSplit.Ratio = ll.savedEditor
	}
	if !ll.inspDragged && !s.regSplit.dragged {
		s.inspectorSplit.Ratio = ll.savedInspector
		s.regSplit.base = ll.savedInspector
	}
	ll.active = false
	ll.lastTarget = ""
}

// tutorialDecorations resolves tutorial highlight anchors targeting docID inside
// text and returns calm soft-tint gvcode background decorations (paired with a
// gutter accent bar in CoverageGutter) without a harsh full-line border.
func tutorialDecorations(text, docID, assembler string, anchors []tutorial.Anchor, p config.Palette) []decoration.Decoration {
	if docID == "" || len(anchors) == 0 || text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	starts := lineStarts(lines)
	bg := gvcolor.MakeColor(p.TutorialHighlight())
	var out []decoration.Decoration
	for _, a := range anchors {
		if a.File != docID {
			continue
		}
		line, ok := tutorial.Resolve(a, docID, text, assembler)
		if !ok || line < 1 || line > len(lines) {
			continue
		}
		idx := line - 1
		start, end := lineColInLine(lines[idx], starts[idx], 0)
		if start >= end {
			continue
		}
		out = append(out, decoration.Decoration{
			Source:     tutorialDecorationSource,
			Start:      start,
			End:        end,
			Background: &decoration.Background{Color: bg},
		})
	}
	return out
}

// tutorialHighlightLines returns the resolved 1-based line numbers for anchors
// targeting docID inside text, or nil when none resolve.
func tutorialHighlightLines(text, docID, assembler string, anchors []tutorial.Anchor) map[int]bool {
	if docID == "" || len(anchors) == 0 || text == "" {
		return nil
	}
	var out map[int]bool
	for _, a := range anchors {
		if a.File != docID {
			continue
		}
		line, ok := tutorial.Resolve(a, docID, text, assembler)
		if !ok || line < 1 {
			continue
		}
		if out == nil {
			out = make(map[int]bool)
		}
		out[line] = true
	}
	return out
}

func isAnchorRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// appendCommentTokens appends syntax tokens for comment starting at rune offset
// tokenStart. When conceal is true, standalone @marker tokens (and anchor-only
// comments including their prefix) are emitted with ScopeHiddenAnchor so the
// buffer text stays untouched for tutorial.Resolve.
func appendCommentTokens(dst []gvsyntax.Token, comment string, tokenStart int, conceal bool) []gvsyntax.Token {
	totalRunes := utf8.RuneCountInString(comment)
	if totalRunes <= 0 {
		return dst
	}
	if !conceal || !strings.ContainsRune(comment, '@') {
		return append(dst, gvsyntax.Token{Start: tokenStart, End: tokenStart + totalRunes, Scope: uitheme.ScopeComment})
	}

	prefixLen := 0
	switch {
	case strings.HasPrefix(comment, "//"):
		prefixLen = 2
	case strings.HasPrefix(comment, "#"), strings.HasPrefix(comment, ";"):
		prefixLen = 1
	}

	// Check if everything after the comment prefix is only whitespace and @markers.
	body := comment[prefixLen:]
	allAnchors := true
	sawAnchor := false
	for i := 0; i < len(body); {
		r, sz := utf8.DecodeRuneInString(body[i:])
		if r == ' ' || r == '\t' {
			i += sz
			continue
		}
		if r == '@' {
			j := i + sz
			nameStart := j
			for j < len(body) {
				nr, nsz := utf8.DecodeRuneInString(body[j:])
				if !isAnchorRune(nr) {
					break
				}
				j += nsz
			}
			if j > nameStart {
				sawAnchor = true
				i = j
				continue
			}
		}
		allAnchors = false
		break
	}
	if sawAnchor && allAnchors {
		return append(dst, gvsyntax.Token{Start: tokenStart, End: tokenStart + totalRunes, Scope: uitheme.ScopeHiddenAnchor})
	}

	emit := func(rStart, rEnd int, scope gvsyntax.StyleScope) {
		if rEnd <= rStart {
			return
		}
		if n := len(dst); n > 0 && dst[n-1].Scope == scope && dst[n-1].End == rStart {
			dst[n-1].End = rEnd
			return
		}
		dst = append(dst, gvsyntax.Token{Start: rStart, End: rEnd, Scope: scope})
	}

	// Split standalone @markers (including immediately preceding whitespace) out
	// as ScopeHiddenAnchor while keeping surrounding prose in ScopeComment.
	rPos := tokenStart
	if prefixLen > 0 {
		emit(tokenStart, tokenStart+prefixLen, uitheme.ScopeComment)
		rPos += prefixLen
	}
	wsStart := -1
	prevSpaceOrStart := true
	i := 0
	for i < len(body) {
		r, sz := utf8.DecodeRuneInString(body[i:])
		if r == ' ' || r == '\t' {
			if wsStart < 0 {
				wsStart = rPos
			}
			emit(rPos, rPos+1, uitheme.ScopeComment)
			rPos++
			i += sz
			prevSpaceOrStart = true
			continue
		}
		if r == '@' && prevSpaceOrStart {
			j := i + sz
			nameRunes := 0
			for j < len(body) {
				nr, nsz := utf8.DecodeRuneInString(body[j:])
				if !isAnchorRune(nr) {
					break
				}
				j += nsz
				nameRunes++
			}
			afterOK := j >= len(body)
			if !afterOK {
				nr, _ := utf8.DecodeRuneInString(body[j:])
				afterOK = nr == ' ' || nr == '\t'
			}
			if nameRunes > 0 && afterOK {
				hideStart := rPos
				if wsStart >= 0 {
					hideStart = wsStart
					// Trim trailing whitespace that belongs to the anchor marker.
					if n := len(dst); n > 0 && dst[n-1].Scope == uitheme.ScopeComment && dst[n-1].End == rPos && dst[n-1].Start <= hideStart {
						if dst[n-1].Start == hideStart {
							dst = dst[:n-1]
						} else {
							dst[n-1].End = hideStart
						}
					}
				}
				emit(hideStart, rPos+1+nameRunes, uitheme.ScopeHiddenAnchor)
				rPos += 1 + nameRunes
				i = j
				wsStart = -1
				prevSpaceOrStart = false
				continue
			}
		}
		emit(rPos, rPos+1, uitheme.ScopeComment)
		rPos++
		i += sz
		wsStart = -1
		prevSpaceOrStart = false
	}
	return dst
}

// shownTutorial returns the tutorial state while the Learn tab shows a lesson, and
// nil otherwise. A lesson is active whenever its folder is open, also when the IDE
// reopened that folder at startup, so everything that guides the user through a
// step outside the Learn tab must ask here.
func (s *Shell) shownTutorial(snap app.StateSnapshot) *app.TutorialState {
	if s.explorer.activeTab != explorerTabLearn || s.explorer.learn.showCatalog {
		return nil
	}
	return snap.Tutorial
}

// openLearn shows the Learn tab, wide enough to read a lesson in.
func (s *Shell) openLearn() {
	s.explorer.OpenLearn()
	if ll := &s.learnLayout; ll.savedExplorer == 0 {
		ll.savedExplorer = s.explorerSplit.Ratio
		s.explorerSplit.Ratio = max(s.explorerSplit.Ratio, 0.30)
		ll.wideExplorer = s.explorerSplit.Ratio
	}
}

// runLessonCommand runs a command on the active lesson and brings the lesson on
// display, where the result of the command shows.
func (s *Shell) runLessonCommand(id app.CommandID, snap app.StateSnapshot) {
	if snap.Tutorial == nil || snap.Tutorial.Active == nil {
		return
	}
	learn, step := &s.explorer.learn, snap.Tutorial.Active.Step
	if s.shownTutorial(snap) == nil || !learn.resetShown {
		learn.armed = actionNone // its confirmation was off screen
	}
	s.openLearn()
	learn.showCatalog = false
	switch id {
	case app.CmdTutorialNext:
		learn.armed = actionNone
		s.ctrl.LessonGoto(step + 1)
	case app.CmdTutorialPrev:
		learn.armed = actionNone
		s.ctrl.LessonGoto(step - 1)
	case app.CmdTutorialHint:
		s.ctrl.LessonRevealHint()
	case app.CmdTutorialReset:
		learn.requestReset(s.ctrl, snap)
		learn.revealReset = learn.armed == actionReset
	}
}

func (s *Shell) wantConcealAnchors() bool {
	return s.tutorialPtr != nil && s.tutorialPtr.Active != nil && !s.showTutorialAnchors
}

func (s *Shell) applyTutorialHighlights(snap app.StateSnapshot) {
	s.tutorialPtr = s.shownTutorial(snap)
	s.tutorialDocID = s.loadedTabID
	s.applyTutorialHighlightsFromPtr()
	if want := s.wantConcealAnchors(); want != s.concealingAnchors {
		s.concealingAnchors = want
		s.rehighlight()
	}
}

func (s *Shell) applyTutorialHighlightsFromPtr() {
	s.editor.ClearDecorations(tutorialDecorationSource)
	if s.tutorialPtr == nil || s.tutorialPtr.Active == nil {
		s.covGutter.SetTutorialLines(nil)
		return
	}
	src := s.sourceText()
	asm := string(s.syntaxAsm)
	anchors := s.tutorialPtr.Active.Highlights
	s.covGutter.SetTutorialLines(tutorialHighlightLines(src, s.loadedTabID, asm, anchors))
	if decs := tutorialDecorations(src, s.loadedTabID, asm, anchors, s.th.Palette); len(decs) > 0 {
		_ = s.editor.AddDecorations(decs...)
	}
}

func tutorialCalloutTarget(tut *app.TutorialState) (panelID, string, bool) {
	if tut == nil || tut.Active == nil {
		return 0, "", false
	}
	switch tut.Active.FocusTarget {
	case "editor":
		return panelEditor, "Step target", true
	case "registers":
		return panelRegisters, "Step target", true
	case "stack":
		return panelInspector, "Step target: Stack", true
	case "memory":
		return panelInspector, "Step target: Memory", true
	case "simd":
		return panelInspector, "Step target: SIMD", true
	case "watch":
		return panelInspector, "Step target: Watch", true
	case "trace":
		return panelInspector, "Step target: Trace", true
	case "disasm":
		return panelEditor, "Step target: Disassembly", true
	case "console":
		return panelConsole, "Step target", true
	default:
		return 0, "", false
	}
}

// calloutStrip puts a row with the badge text above panel w, where it covers none
// of the panel's buttons. The caller keeps the row while the panel holds the
// focus: if it went away, a click would move the button from under the pointer.
func (s *Shell) calloutStrip(text string, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						return fillMinRect(gtx, s.th.Palette.HeaderBg)
					},
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, s.th, config.SectionMenu, text, s.th.Palette.Accent, s.th.Palette.Bg)
							})
						})
					},
				)
			}),
			layout.Flexed(1, w),
		)
	}
}
