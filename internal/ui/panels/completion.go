package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"asm-ide/internal/config"
	"asm-ide/internal/lang"
	"asm-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/oligo/gvcode"
)

// asmTriggerPolicy implements gvcode.TriggerPolicy for Intel/NASM and AT&T/GAS
// assembly, keeping leading '.' and '%' inside the replacement prefix so
// accepting a completion never doubles sigils (e.g. "%%rax" or "..text").
type asmTriggerPolicy struct {
	shell *Shell
}

func (p *asmTriggerPolicy) CanStart(trigger gvcode.Trigger, ctx gvcode.CompletionContext) bool {
	if ctx.Input == "" {
		return true
	}
	src := p.shell.editor.Text()
	if inAsmComment(src, ctx.Position.Runes) {
		return false
	}
	runes := []rune(src)
	pos := min(max(ctx.Position.Runes, 0), len(runes))
	lineStart := pos
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	before := string(runes[lineStart:pos])
	beforeLower := strings.ToLower(before)
	isIncludeLine := strings.Contains(beforeLower, ".include") || strings.Contains(beforeLower, "%include")
	if isIncludeLine {
		if ctx.Input == `"` || ctx.Input == "/" {
			return lang.HasUnclosedQuote(before)
		}
		if !lang.HasUnclosedQuote(before) {
			return false
		}
		r := []rune(ctx.Input)
		return len(r) == 1 && (isAsmIdentStart(r[0]) || r[0] == '.' || r[0] == '_' || r[0] == '-')
	}
	if lang.HasUnclosedQuote(before) || ctx.Input == `"` {
		return false
	}
	if ctx.Input == "." || ctx.Input == "%" || ctx.Input == "/" || ctx.Input == "_" {
		return true
	}
	r := []rune(ctx.Input)
	return len(r) == 1 && isAsmIdentStart(r[0])
}

func (p *asmTriggerPolicy) PrefixRange(_ gvcode.Trigger, _ gvcode.CompletionTriggerKind, ctx gvcode.CompletionContext) gvcode.EditRange {
	src := p.shell.editor.Text()
	runes := []rune(src)
	pos := min(max(ctx.Position.Runes, 0), len(runes))

	// Inside include quotes, replace up to the opening quote.
	lineStart := pos
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	line0 := 0
	for _, r := range runes[:lineStart] {
		if r == '\n' {
			line0++
		}
	}
	before := string(runes[lineStart:pos])
	beforeLower := strings.ToLower(before)
	if (strings.Contains(beforeLower, ".include") || strings.Contains(beforeLower, "%include")) && lang.HasUnclosedQuote(before) {
		start := pos
		for start > lineStart && runes[start-1] != '"' && runes[start-1] != '\'' {
			start--
		}
		return gvcode.EditRange{
			Start: gvcode.Position{Line: line0, Column: start - lineStart, Runes: start},
			End:   gvcode.Position{Line: line0, Column: pos - lineStart, Runes: pos},
		}
	}

	start := pos
	for start > lineStart {
		ch := runes[start-1]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			start--
			continue
		}
		if ch == '.' || ch == '%' {
			start--
		}
		break
	}
	return gvcode.EditRange{
		Start: gvcode.Position{Line: line0, Column: start - lineStart, Runes: start},
		End:   gvcode.Position{Line: line0, Column: pos - lineStart, Runes: pos},
	}
}

func (p *asmTriggerPolicy) ShouldCancel(_ gvcode.Trigger, kind gvcode.CompletionTriggerKind, _ string, _ gvcode.CompletionContext, prefix string) bool {
	if prefix == "" && kind != gvcode.KeyTrigger {
		return true
	}
	return strings.ContainsAny(prefix, " \t\n,;#()[]{}")
}

// asmCompletor implements gvcode.Completor backed by app.Controller.WorkspaceIndex.
type asmCompletor struct {
	shell  *Shell
	policy *asmTriggerPolicy
	manual bool // the current list was opened with Ctrl+Space, not by typing
}

func (c *asmCompletor) Trigger() gvcode.Trigger {
	var tr gvcode.Trigger
	tr.Characters = []string{".", "%", `"`, "/"}
	tr.Policy = c.policy
	tr.KeyBinding.Name = key.NameSpace
	tr.KeyBinding.Modifiers = key.ModCtrl
	return tr
}

func (c *asmCompletor) Suggest(ctx gvcode.CompletionContext) []gvcode.CompletionCandidate {
	c.manual = ctx.Input == ""
	s := c.shell
	rng := c.policy.PrefixRange(c.Trigger(), gvcode.AutoTrigger, ctx)
	runes := []rune(s.editor.Text())
	start := min(max(rng.Start.Runes, 0), len(runes))
	end := min(max(rng.End.Runes, start), len(runes))
	prefix := string(runes[start:end])

	idx := s.ctrl.WorkspaceIndex()
	before := string(runes[:end])
	before = before[strings.LastIndexByte(before, '\n')+1:]
	items := idx.Complete(before, prefix, s.syntaxFlavor, string(s.syntaxAsm))
	out := make([]gvcode.CompletionCandidate, len(items))
	for i, it := range items {
		out[i] = gvcode.CompletionCandidate{
			Label:       it.Label,
			TextEdit:    gvcode.NewTextEditWithPos(it.InsertText, rng.Start, rng.End),
			Description: it.Detail,
			Kind:        string(it.Kind),
			FilterText:  it.FilterText,
		}
	}
	return out
}

// FilterAndRank narrows candidates to those containing pattern. It returns none
// when pattern is already a complete candidate, so that Enter starts a new line
// after "push rbx" instead of accepting rbx. A list opened by hand stays.
func (c *asmCompletor) FilterAndRank(pattern string, candidates []gvcode.CompletionCandidate) []gvcode.CompletionCandidate {
	if pattern == "" {
		return slices.Clone(candidates)
	}
	q := strings.ToLower(pattern)
	out := make([]gvcode.CompletionCandidate, 0, len(candidates))
	for _, cand := range candidates {
		label := strings.ToLower(cand.Label)
		if label == q && !c.manual {
			return nil
		}
		if strings.HasPrefix(label, q) || strings.Contains(label, q) {
			out = append(out, cand)
		}
	}
	return out
}

// asmCompletionPopup is a theme-compliant gvcode.CompletionPopup using only
// ResolvedTheme.Palette and SectionEditor typography (zero hardcoded colors).
type asmCompletionPopup struct {
	shell   *Shell
	cmp     gvcode.Completion
	list    widget.List
	focused int
	count   int
	rows    []widget.Clickable
	active  bool
}

func newAsmCompletionPopup(shell *Shell, cmp gvcode.Completion) *asmCompletionPopup {
	p := &asmCompletionPopup{
		shell: shell,
		cmp:   cmp,
	}
	p.list.Axis = layout.Vertical
	return p
}

func (p *asmCompletionPopup) registerCommands() {
	if p.active {
		return
	}
	p.active = true
	ed := p.shell.editor
	ed.RegisterCommand(p, key.Filter{Name: key.NameUpArrow}, func(gtx layout.Context, _ key.Event) gvcode.EditorEvent {
		if p.count > 0 {
			p.focused = (p.focused - 1 + p.count) % p.count
			p.list.ScrollTo(p.focused)
			gtx.Execute(op.InvalidateCmd{})
		}
		return nil
	})
	ed.RegisterCommand(p, key.Filter{Name: key.NameDownArrow}, func(gtx layout.Context, _ key.Event) gvcode.EditorEvent {
		if p.count > 0 {
			p.focused = (p.focused + 1) % p.count
			p.list.ScrollTo(p.focused)
			gtx.Execute(op.InvalidateCmd{})
		}
		return nil
	})
	confirm := func(gtx layout.Context, _ key.Event) gvcode.EditorEvent {
		if p.count > 0 {
			p.onConfirm(p.focused)
			gtx.Execute(op.InvalidateCmd{})
		}
		return nil
	}
	ed.RegisterCommand(p, key.Filter{Name: key.NameReturn}, confirm)
	ed.RegisterCommand(p, key.Filter{Name: key.NameEnter}, confirm)
	ed.RegisterCommand(p, key.Filter{Name: key.NameTab}, confirm)
	ed.RegisterCommand(p, key.Filter{Name: key.NameEscape}, func(gtx layout.Context, _ key.Event) gvcode.EditorEvent {
		p.cmp.Cancel()
		p.reset()
		gtx.Execute(op.InvalidateCmd{})
		return nil
	})
}

func (p *asmCompletionPopup) reset() {
	if !p.active {
		return
	}
	p.active = false
	p.focused = 0
	p.count = 0
	p.shell.editor.RemoveCommands(p)
}

func (p *asmCompletionPopup) onConfirm(idx int) {
	p.cmp.OnConfirm(idx)
	p.reset()
	s := p.shell
	s.ctrl.UpdateTabContent(s.loadedTabID, s.editor.Text())
	s.rehighlight()
	s.refreshSyntaxFlavor(s.syntaxAsm)
}

func (p *asmCompletionPopup) Layout(gtx layout.Context, items []gvcode.CompletionCandidate) layout.Dimensions {
	if len(items) == 0 {
		p.reset()
		return layout.Dimensions{}
	}
	p.registerCommands()
	p.count = len(items)
	if p.focused >= p.count {
		p.focused = 0
	}
	for len(p.rows) < len(items) {
		p.rows = append(p.rows, widget.Clickable{})
	}
	for i := range items {
		if p.rows[i].Clicked(gtx) {
			p.onConfirm(i)
			gtx.Execute(op.InvalidateCmd{})
			return layout.Dimensions{}
		}
	}

	th := p.shell.th
	pal := th.Palette
	maxW := gtx.Dp(unit.Dp(420))
	maxH := gtx.Dp(unit.Dp(240))
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, maxW)
	gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, maxH)
	gtx.Constraints.Min.X = min(gtx.Dp(unit.Dp(240)), gtx.Constraints.Max.X)
	gtx.Constraints.Min.Y = 0

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			r := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(unit.Dp(4)))
			paint.FillShape(gtx.Ops, pal.PanelBg, r.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, pal.Border, clip.Stroke{Path: r.Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return p.list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
							it := items[i]
							rowBg := pal.PanelBg
							if i == p.focused {
								rowBg = pal.SelectionBg
							}
							kindColor := completionKindColor(it.Kind, pal)
							return p.rows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Background{}.Layout(gtx,
									func(gtx layout.Context) layout.Dimensions {
										components.FillRect(gtx, rowBg)
										return layout.Dimensions{Size: gtx.Constraints.Min}
									},
									func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													badge := completionKindBadge(it.Kind)
													return components.Pill(gtx, th, config.SectionWorkspace, badge, pal.Bg, kindColor)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													l := th.Label(config.SectionEditor, font.SemiBold, it.Label)
													l.Color = pal.Text
													l.MaxLines = 1
													return l.Layout(gtx)
												}),
												layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													l := th.Label(config.SectionWorkspace, font.Normal, it.Description)
													l.Color = pal.TextMuted
													l.MaxLines = 1
													return l.Layout(gtx)
												}),
											)
										})
									},
								)
							})
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.HDivider(gtx, pal.Border)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, fmt.Sprintf("%d / %d", p.focused+1, len(items)))
							l.Color = pal.TextMuted
							return l.Layout(gtx)
						})
					}),
				)
			})
		},
	)
}

func completionKindBadge(kind string) string {
	switch kind {
	case "mnemonic":
		return "op"
	case "register":
		return "reg"
	case "directive":
		return "dir"
	case "label":
		return "lbl"
	case "macro":
		return "mac"
	case "file":
		return "fil"
	default:
		return "sym"
	}
}

func completionKindColor(kind string, p config.Palette) color.NRGBA {
	switch kind {
	case "mnemonic":
		return p.Mnemonic
	case "register":
		return p.Register
	case "directive":
		return p.Directive
	case "label", "macro":
		return p.Label
	default:
		return p.Accent
	}
}

func inAsmComment(src string, runeOff int) bool {
	runes := []rune(src)
	pos := min(max(runeOff, 0), len(runes))
	lineStart := pos
	for lineStart > 0 && runes[lineStart-1] != '\n' {
		lineStart--
	}
	before := string(runes[lineStart:pos])
	return len(lang.StripComment(before)) < len(before)
}

func isAsmIdentStart(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
}

// Keep lang referenced cleanly if needed across platforms.
var _ = lang.SyntaxIntel
