package panels

import (
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
)

const findDecorationSource = "asm-find"

// FindBar is a collapsible inline Find/Replace bar mounted directly below the
// editor info bar. ReplaceAll uses gvcode.Editor.ReplaceAll so multiple
// replacements revert in a single undo step.
type FindBar struct {
	text func() string // the text of the shown editor, or nil

	open        bool
	replaceMode bool
	focusFind   bool

	findInput    widget.Editor
	replaceInput widget.Editor

	caseSensitive bool
	wholeWord     bool
	regex         bool

	btnPrev    widget.Clickable
	btnNext    widget.Clickable
	btnCase    widget.Clickable
	btnWord    widget.Clickable
	btnRegex   widget.Clickable
	btnReplTog widget.Clickable
	btnReplace widget.Clickable
	btnAll     widget.Clickable
	btnClose   widget.Clickable

	lastQuery string
	lastOpts  lang.SearchOptions
	lastText  string
	matches   []lang.TextMatch
	activeIdx int
	navigated bool
	version   uint64
	errMsg    string
	stale     bool // the input is for a text that is gone: replace nothing
}

func newFindBar() *FindBar {
	return &FindBar{
		findInput:    widget.Editor{SingleLine: true, Submit: true},
		replaceInput: widget.Editor{SingleLine: true, Submit: true},
	}
}

// OpenFind opens the bar in Find mode, optionally seeding the query.
func (f *FindBar) OpenFind(seed string) {
	f.open = true
	f.replaceMode = false
	f.focusFind = true
	f.version++
	if seed != "" {
		f.findInput.SetText(seed)
	}
}

// OpenReplace opens the bar in Replace mode, optionally seeding the query.
func (f *FindBar) OpenReplace(seed string) {
	f.open = true
	f.replaceMode = true
	f.focusFind = true
	f.version++
	if seed != "" {
		f.findInput.SetText(seed)
	}
}

// Close hides the bar and clears active match state.
func (f *FindBar) Close() {
	f.open = false
	f.focusFind = false
	f.matches = nil
	f.activeIdx = 0
	f.navigated = false
	f.errMsg = ""
	f.version++
}

// Open reports whether the Find/Replace bar is currently visible.
func (f *FindBar) Open() bool {
	return f.open
}

func (f *FindBar) opts() lang.SearchOptions {
	return lang.SearchOptions{
		CaseSensitive: f.caseSensitive,
		WholeWord:     f.wholeWord,
		Regex:         f.regex,
	}
}

// editorText returns ed's text, without copying an unchanged one where the
// shell gave the bar its cache.
func (f *FindBar) editorText(ed *gvcode.Editor) string {
	if f.text != nil {
		return f.text()
	}
	return ed.Text()
}

// Refresh recomputes match spans whenever the query, options, or text change.
func (f *FindBar) Refresh(text string) {
	query := f.findInput.Text()
	opts := f.opts()
	if query == f.lastQuery && opts == f.lastOpts && text == f.lastText {
		return
	}
	f.lastQuery = query
	f.lastOpts = opts
	f.lastText = text
	f.navigated = false
	f.version++
	if query == "" {
		f.matches = nil
		f.activeIdx = 0
		f.errMsg = ""
		return
	}
	matches, err := lang.FindMatches(text, query, opts)
	if err != nil {
		f.matches = nil
		f.activeIdx = 0
		f.errMsg = err.Error()
		return
	}
	f.errMsg = ""
	f.matches = matches
	if len(matches) == 0 {
		f.activeIdx = 0
	} else if f.activeIdx >= len(matches) {
		f.activeIdx = 0
	}
}

// Decorations outlines every match and underlines the active one. It fills
// neither: a fill would look like the selection.
func (f *FindBar) Decorations(p config.Palette) []decoration.Decoration {
	if !f.open || len(f.matches) == 0 {
		return nil
	}
	decs := make([]decoration.Decoration, len(f.matches))
	for i, m := range f.matches {
		border := gvcolor.MakeColor(p.Accent)
		var underline *decoration.Underline
		if i == f.activeIdx {
			border = gvcolor.MakeColor(p.FocusRing)
			underline = &decoration.Underline{Color: border}
		}
		decs[i] = decoration.Decoration{
			Source:    findDecorationSource,
			Priority:  2,
			Start:     m.Start,
			End:       m.End,
			Border:    &decoration.Border{Color: border},
			Underline: underline,
		}
	}
	return decs
}

// NextMatch advances the active match and moves the editor selection to it.
func (f *FindBar) NextMatch(ed *gvcode.Editor) {
	if len(f.matches) == 0 {
		return
	}
	f.activeIdx = (f.activeIdx + 1) % len(f.matches)
	f.navigated = true
	f.version++
	m := f.matches[f.activeIdx]
	ed.SetCaret(m.Start, m.End)
}

// PrevMatch moves to the previous match and selects it.
func (f *FindBar) PrevMatch(ed *gvcode.Editor) {
	if len(f.matches) == 0 {
		return
	}
	f.activeIdx = (f.activeIdx - 1 + len(f.matches)) % len(f.matches)
	f.navigated = true
	f.version++
	m := f.matches[f.activeIdx]
	ed.SetCaret(m.Start, m.End)
}

// ReplaceActive replaces the currently active match via gvcode.ReplaceAll.
func (f *FindBar) ReplaceActive(ed *gvcode.Editor, onEdit func()) {
	if f.stale || len(f.matches) == 0 || f.activeIdx >= len(f.matches) {
		return
	}
	m := f.matches[f.activeIdx]
	ed.ReplaceAll([]gvcode.TextRange{{Start: m.Start, End: m.End}}, f.replaceInput.Text())
	f.lastText = ""
	f.version++
	if onEdit != nil {
		onEdit()
	}
}

// ReplaceAllMatches replaces all current matches in a single gvcode undo step.
func (f *FindBar) ReplaceAllMatches(ed *gvcode.Editor, onEdit func()) {
	if f.stale || len(f.matches) == 0 {
		return
	}
	ranges := make([]gvcode.TextRange, len(f.matches))
	for i, m := range f.matches {
		ranges[i] = gvcode.TextRange{Start: m.Start, End: m.End}
	}
	ed.ReplaceAll(ranges, f.replaceInput.Text())
	f.lastText = ""
	f.version++
	if onEdit != nil {
		onEdit()
	}
}

// Update acts on the input queued for the bar. Shell calls it before it can load
// another tab, so that the input reaches the text it was typed or clicked at.
func (f *FindBar) Update(gtx layout.Context, ed *gvcode.Editor, onEdit func()) {
	if !f.open {
		return
	}
	for {
		ev, ok := f.findInput.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			f.Refresh(f.editorText(ed))
			if !f.navigated && len(f.matches) > 0 {
				m := f.matches[f.activeIdx]
				ed.SetCaret(m.Start, m.End)
				f.navigated = true
				f.version++
			} else {
				f.NextMatch(ed)
			}
		}
	}
	for {
		ev, ok := f.replaceInput.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			f.Refresh(f.editorText(ed))
			f.ReplaceActive(ed, onEdit)
		}
	}
	if f.btnCase.Clicked(gtx) {
		f.caseSensitive = !f.caseSensitive
	}
	if f.btnWord.Clicked(gtx) {
		f.wholeWord = !f.wholeWord
	}
	if f.btnRegex.Clicked(gtx) {
		f.regex = !f.regex
	}
	if f.btnReplTog.Clicked(gtx) {
		f.replaceMode = !f.replaceMode
	}
	if f.btnPrev.Clicked(gtx) {
		f.Refresh(f.editorText(ed))
		f.PrevMatch(ed)
	}
	if f.btnNext.Clicked(gtx) {
		f.Refresh(f.editorText(ed))
		f.NextMatch(ed)
	}
	if f.btnReplace.Clicked(gtx) {
		f.Refresh(f.editorText(ed))
		f.ReplaceActive(ed, onEdit)
	}
	if f.btnAll.Clicked(gtx) {
		f.Refresh(f.editorText(ed))
		f.ReplaceAllMatches(ed, onEdit)
	}
	if f.btnClose.Clicked(gtx) {
		f.Close()
		ed.ClearDecorations(findDecorationSource)
		gtx.Execute(key.FocusCmd{Tag: ed})
	}
}

// Layout renders the inline Find/Replace bar and dispatches its interactions.
func (f *FindBar) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, ed *gvcode.Editor, onEdit func()) layout.Dimensions {
	if f.open && f.focusFind {
		f.focusFind = false
		gtx.Execute(key.FocusCmd{Tag: &f.findInput})
	}
	f.Update(gtx, ed, onEdit)
	if !f.open {
		return layout.Dimensions{}
	}
	p := th.Palette

	f.Refresh(f.editorText(ed))
	counter := "0 / 0"
	counterColor := p.TextMuted
	if f.errMsg != "" {
		counter = f.errMsg
		counterColor = p.Danger
	} else if len(f.matches) > 0 {
		counter = fmt.Sprintf("%d / %d", f.activeIdx+1, len(f.matches))
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return components.TextField(gtx, th, config.SectionWorkspace, &f.findInput, "Find…")
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := th.Label(config.SectionWorkspace, font.Normal, counter)
								l.Color = counterColor
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnPrev, "Prev", p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnNext, "Next", p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnCase, "Aa", p.Accent, f.caseSensitive)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnWord, "W", p.Accent, f.wholeWord)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnRegex, ".*", p.Accent, f.regex)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnReplTog, "Repl", p.Accent, f.replaceMode)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnClose, "×", p.TextMuted, false)
							}),
						)
					}),
				}
				if f.replaceMode {
					rows = append(rows,
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return components.TextField(gtx, th, config.SectionWorkspace, &f.replaceInput, "Replace…")
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnReplace, "Replace", p.Accent, false)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionWorkspace, &f.btnAll, "All", p.Warning, true)
								}),
							)
						}),
					)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
	)
}
