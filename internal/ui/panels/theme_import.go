package panels

import (
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"sync"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const (
	importThemeTitle   = "Import VS Code Theme"
	importThemeAction  = importThemeTitle + "…"
	importListWidth    = unit.Dp(380)
	minPreviewWidth    = unit.Dp(260) // narrower previews go one below the other
	importButtonMargin = unit.Dp(12)
)

// themeImportDialog lets the user choose a VS Code theme, compare it with its
// more readable version, and import either. The Controller does the work; the
// dialog holds the choice.
type themeImportDialog struct {
	open     bool
	focused  bool   // the first control already took the focus
	session  uint64 // counts openings, to tell a late file dialog from a current one
	saved    uint64 // ThemeImportState.Saved when opened
	selected int
	improve  bool

	scrimTag, panelTag int
	theme              components.Dropdown
	btnOpenFile        widget.Clickable
	path               widget.Editor
	showPath           bool // the system's file dialog failed, so paths are typed
	btnOpenPath        widget.Clickable
	btnImprove         widget.Clickable
	btnCancel          widget.Clickable
	btnImport          widget.Clickable
	body               widget.List
	listRoom           components.Room // around the theme list in the last frame
	pickErr            string

	// Built when the themes, the selection or the window's theme change.
	version  uint64
	options  []components.Option
	base     *uitheme.ResolvedTheme
	shown    int
	previews [2]*uitheme.ResolvedTheme // original, improved
}

// Open shows the dialog and looks for installed themes.
func (d *themeImportDialog) Open(ctrl *app.Controller) {
	*d = themeImportDialog{open: true, session: d.session + 1, saved: ctrl.Snapshot().ThemeImport.Saved}
	d.theme.Width = importListWidth
	d.path.SingleLine = true
	d.path.Submit = true
	d.body.Axis = layout.Vertical
	ctrl.ScanVSCodeThemes()
}

// IsOpen reports whether the dialog is on screen.
func (d *themeImportDialog) IsOpen() bool { return d.open }

// Close hides the dialog. An import under way still completes.
func (d *themeImportDialog) Close() { d.open = false }

// dismissPopup closes the open theme list and reports whether there was one.
func (d *themeImportDialog) dismissPopup() bool {
	open := d.theme.IsOpen()
	d.theme.Close()
	return open
}

// current returns the selected theme.
func (d *themeImportDialog) current(st app.ThemeImportState) (config.VSCodeTheme, bool) {
	if d.selected < 0 || d.selected >= len(st.Themes) {
		return config.VSCodeTheme{}, false
	}
	return st.Themes[d.selected], true
}

// sync follows the themes that the Controller publishes. A theme opened from a
// file is selected, else the first one, which is in use when any is.
func (d *themeImportDialog) sync(st app.ThemeImportState) {
	if d.version == st.Version {
		return
	}
	d.version = st.Version
	d.selected = max(st.Opened, 0)
	d.base = nil
	d.theme.Close()
	d.options = make([]components.Option, len(st.Themes))
	for i, th := range st.Themes {
		label := th.Name
		if len(th.Editors) > 0 {
			label += " (" + strings.Join(th.Editors, ", ") + ")"
		}
		if len(th.InUse) > 0 {
			label += " · in use"
		}
		d.options[i] = components.Option{Value: strconv.Itoa(i), Label: label}
	}
}

// handleActions applies this frame's input. It returns true when the dialog
// closed.
func (d *themeImportDialog) handleActions(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot, pick func(session uint64)) bool {
	st := snap.ThemeImport
	if st.Saved != d.saved || d.btnCancel.Clicked(gtx) {
		d.Close()
		return true
	}
	d.sync(st)
	if v, ok := d.theme.Update(gtx, func() []components.Option { return d.options }, strconv.Itoa(d.selected)); ok {
		d.selected, _ = strconv.Atoi(v)
		d.body.Position = layout.Position{}
	}
	if d.btnOpenFile.Clicked(gtx) {
		pick(d.session)
	}
	submitted := d.btnOpenPath.Clicked(gtx)
	for {
		ev, ok := d.path.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if path := strings.TrimSpace(d.path.Text()); submitted && path != "" {
		d.pickErr = ""
		ctrl.OpenVSCodeTheme(path)
	}
	if d.btnImprove.Clicked(gtx) {
		d.improve = !d.improve
	}
	if d.btnImport.Clicked(gtx) {
		if th, ok := d.current(st); ok {
			ctrl.ImportVSCodeTheme(th, d.improve)
		}
	}
	return false
}

// pickedFile takes the answer of the system's file dialog. It is ignored when
// the import dialog that asked is gone.
func (d *themeImportDialog) pickedFile(ctrl *app.Controller, session uint64, path string, err error) {
	switch {
	case !d.open || session != d.session:
	case err != nil:
		d.pickErr, d.showPath = err.Error(), true
		d.body.Position = layout.Position{}
	default:
		d.pickErr = ""
		ctrl.OpenVSCodeTheme(path)
	}
}

// Layout draws the dialog over the window.
func (d *themeImportDialog) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	d.sync(snap.ThemeImport)
	d.syncPreviews(th, snap.ThemeImport)
	// A control that is not on screen cannot take the focus, and the list only
	// appears once the scan is over.
	switch {
	case d.focused:
	case len(d.options) > 0:
		d.focused = true
		d.theme.Focus(gtx)
	case !snap.ThemeImport.Busy:
		d.focused = true
		gtx.Execute(key.FocusCmd{Tag: &d.btnOpenFile})
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			drainPointerEvents(gtx, &d.scrimTag)
			components.FillRect(gtx, scrimBackdropColor)
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, &d.scrimTag)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutPanel(gtx, th, snap)
			})
		}),
	)
}

// syncPreviews gives the previews a copy of the window's theme that differs in
// its palette.
func (d *themeImportDialog) syncPreviews(th *uitheme.ResolvedTheme, st app.ThemeImportState) {
	if d.base == th && d.shown == d.selected {
		return
	}
	d.base, d.shown = th, d.selected
	d.previews = [2]*uitheme.ResolvedTheme{}
	if t, ok := d.current(st); ok {
		for i, p := range []config.Palette{t.Original, t.Improved} {
			preview := *th
			preview.Palette = p
			d.previews[i] = &preview
		}
	}
}

func (d *themeImportDialog) layoutPanel(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	margin := gtx.Dp(unit.Dp(32))
	sz := image.Pt(
		min(gtx.Dp(unit.Dp(860)), max(gtx.Constraints.Max.X-margin, 0)),
		min(gtx.Dp(unit.Dp(440)), max(gtx.Constraints.Max.Y-margin, 0)),
	)
	if sz.X == 0 || sz.Y == 0 {
		return layout.Dimensions{}
	}
	gtx.Constraints = layout.Exact(sz)
	rr := clip.UniformRRect(image.Rectangle{Max: sz}, min(gtx.Dp(unit.Dp(8)), min(sz.X, sz.Y)/2))
	drainPointerEvents(gtx, &d.panelTag)

	stack := rr.Push(gtx.Ops)
	event.Op(gtx.Ops, &d.panelTag)
	components.FillRect(gtx, p.PanelBg)
	above := 0
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := layout.UniformInset(importButtonMargin).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return importText(gtx, th, font.Bold, importThemeTitle, p.Text)
			})
			above = dims.Size.Y
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			dims := layout.Inset{Left: importButtonMargin, Right: importButtonMargin, Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutSource(gtx, th)
			})
			d.listRoom = components.Room{Above: above, Below: sz.Y - above - dims.Size.Y}
			return dims
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return d.layoutBody(gtx, th, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return d.layoutButtons(gtx, th, snap.ThemeImport)
			})
		}),
	)
	stack.Pop()
	paint.FillShape(gtx.Ops, p.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(max(gtx.Dp(unit.Dp(1)), 1))}.Op())
	return layout.Dimensions{Size: sz}
}

// layoutSource draws the theme list and the button that opens a file.
func (d *themeImportDialog) layoutSource(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	p := th.Palette
	var children []layout.Widget
	if len(d.options) > 0 {
		children = append(children, func(gtx layout.Context) layout.Dimensions {
			return d.theme.Layout(gtx, th, config.SectionMenu, d.options[min(d.selected, len(d.options)-1)], d.listRoom)
		})
	}
	children = append(children, func(gtx layout.Context) layout.Dimensions {
		return components.CompactButton(gtx, th, config.SectionMenu, &d.btnOpenFile, "Open file…", p.Accent, false)
	})
	return components.Flow(gtx, unit.Dp(8), children...)
}

func (d *themeImportDialog) layoutPath(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return components.TextField(gtx, th, config.SectionMenu, &d.path, "Path to a theme .json file")
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, &d.btnOpenPath, "Open", th.Palette.Accent, false)
		}),
	)
}

func (d *themeImportDialog) layoutBody(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p, st := th.Palette, snap.ThemeImport
	var rows []layout.Widget
	text := func(msg string, col color.NRGBA) {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return importText(gtx, th, font.Normal, msg, col)
			})
		})
	}
	if d.showPath {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions { return d.layoutPath(gtx, th) })
	}
	for _, msg := range []string{d.pickErr, st.Err} {
		if msg != "" {
			text(msg, p.Danger)
		}
	}
	t, ok := d.current(st)
	// Above the previews, which can fill a small window.
	if ok && snap.Config.Accessibility.HighContrast {
		text("High Contrast Mode is on, so this theme will not show until you turn it off.", p.Warning)
	}
	if ok && len(snap.Config.ThemeOverrides) > 0 {
		text("Your custom colors still apply on top of this theme.", p.Warning)
	}
	switch {
	case ok:
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return d.layoutPreviews(gtx, th, len(t.Issues) > 0)
		})
		if len(t.Issues) == 0 {
			text("All colors are easy to read.", p.Text)
			break
		}
		text("Hard to read: "+tokenNames(t.Issues), p.Text)
		if d.improve && len(t.Unfixed) > 0 {
			text("Still hard to read: "+tokenNames(t.Unfixed), p.Warning)
		}
	case st.Busy:
		text("Looking for themes…", p.TextMuted)
	default:
		text("No VS Code themes found. Open a theme file instead.", p.Text)
	}
	switch st.Skipped {
	case 0:
	case 1:
		text("1 theme could not be read.", p.TextMuted)
	default:
		text(fmt.Sprintf("%d themes could not be read.", st.Skipped), p.TextMuted)
	}
	return layout.Inset{Left: importButtonMargin, Right: importButtonMargin}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(th.Material, &d.body).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			return rows[i](gtx)
		})
	})
}

// layoutImprove draws the contrast switch. The label gives way in a narrow
// window, never the button.
func (d *themeImportDialog) layoutImprove(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	label, accent := "OFF", th.Palette.TextMuted
	if d.improve {
		label, accent = "ON", th.Palette.Success
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, &d.btnImprove, label, accent, d.improve)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Flexed(1, previewLabel(th, config.SectionMenu, "Improve contrast", th.Palette.Text, font.SemiBold)),
	)
}

// layoutButtons draws the row that stays in view whatever the body holds.
func (d *themeImportDialog) layoutButtons(gtx layout.Context, th *uitheme.ResolvedTheme, st app.ThemeImportState) layout.Dimensions {
	t, ok := d.current(st)
	maxImport := gtx.Constraints.Max.X * 2 / 5 // the name of a replaced theme can be long
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if !ok || len(t.Issues) == 0 {
				return flexSpacer(gtx)
			}
			return d.layoutImprove(gtx, th)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, &d.btnCancel, "Cancel", th.Palette.Accent, false)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !ok {
				return layout.Dimensions{}
			}
			label := "Import"
			if t.Replaces != "" {
				label = fmt.Sprintf("Replace \"%s\"", t.Replaces)
			}
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, maxImport)
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, th, config.SectionMenu, &d.btnImport, label, th.Palette.Accent, true)
			})
		}),
	)
}

// layoutPreviews draws the original and, if both, its improved version, side by
// side where there is room. A thick border marks the one to be imported.
func (d *themeImportDialog) layoutPreviews(gtx layout.Context, th *uitheme.ResolvedTheme, both bool) layout.Dimensions {
	original := func(gtx layout.Context) layout.Dimensions {
		return layoutThemePreview(gtx, th, d.previews[0], "Original", !both || !d.improve)
	}
	if !both {
		return original(gtx)
	}
	improved := func(gtx layout.Context) layout.Dimensions {
		return layoutThemePreview(gtx, th, d.previews[1], "Improved contrast", d.improve)
	}
	gap := unit.Dp(12)
	if (gtx.Constraints.Max.X-gtx.Dp(gap))/2 < gtx.Dp(minPreviewWidth) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(original), layout.Rigid(layout.Spacer{Height: gap}.Layout), layout.Rigid(improved))
	}
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1, original), layout.Rigid(layout.Spacer{Width: gap}.Layout), layout.Flexed(1, improved))
}

func importText(gtx layout.Context, th *uitheme.ResolvedTheme, weight font.Weight, msg string, col color.NRGBA) layout.Dimensions {
	gtx.Constraints.Min = image.Point{}
	l := th.Label(config.SectionMenu, weight, msg)
	l.Color = col
	return l.Layout(gtx)
}

func tokenNames(keys []string) string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = config.PaletteKeyName(key)
	}
	return strings.Join(names, ", ")
}

const previewSource = `section .text      ; code
_start:
    mov rax, 60    ; exit
    lea rsi, [msg]
    syscall
msg: db "Hi", 10`

// Lines of previewSource, from 0, that show the marks of the editor.
const (
	previewBreakpoint = 1
	previewCaret      = 2
	previewStopped    = 3
)

type previewSpan struct {
	text string
	kind lang.TokenKind // 0 for plain text
}

// previewLines holds previewSource split into colored spans, by line.
var previewLines = sync.OnceValue(func() [][]previewSpan {
	lines := make([][]previewSpan, 1)
	add := func(text string, kind lang.TokenKind) {
		for i, part := range strings.Split(text, "\n") {
			if i > 0 {
				lines = append(lines, nil)
			}
			if part != "" {
				last := len(lines) - 1
				lines[last] = append(lines[last], previewSpan{part, kind})
			}
		}
	}
	pos := 0 // previewSource is ASCII, so rune offsets are byte offsets
	for _, tok := range lang.TokenizeX86(previewSource, "nasm") {
		add(previewSource[pos:tok.Start], 0)
		add(previewSource[tok.Start:tok.End], tok.Kind)
		pos = tok.End
	}
	add(previewSource[pos:], 0)
	return lines
})

func previewSpanStyle(p config.Palette, kind lang.TokenKind) (color.NRGBA, font.Weight, font.Style) {
	switch kind {
	case lang.TokenMnemonic, lang.TokenUnusualMnemonic:
		return p.Mnemonic, font.Bold, font.Regular
	case lang.TokenRegister:
		return p.Register, font.Normal, font.Regular
	case lang.TokenDirective:
		return p.Directive, font.Normal, font.Regular
	case lang.TokenLabel:
		return p.Label, font.Bold, font.Regular
	case lang.TokenNumber:
		return p.Number, font.Normal, font.Regular
	case lang.TokenString:
		return p.String, font.Normal, font.Regular
	case lang.TokenComment:
		return p.Comment, font.Normal, font.Italic
	default:
		return p.Text, font.Normal, font.Regular
	}
}

// layoutThemePreview draws a small editor and register view in the colors of
// preview, under a title in the colors of th.
func layoutThemePreview(gtx layout.Context, th, preview *uitheme.ResolvedTheme, title string, chosen bool) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return importText(gtx, th, font.SemiBold, title, th.Palette.Text)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			border, width := th.Palette.Border, unit.Dp(1)
			if chosen {
				border, width = th.Palette.Accent, unit.Dp(2)
			}
			return widget.Border{Color: border, Width: width}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(2)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layoutPreviewContent(gtx, preview)
				})
			})
		}),
	)
}

func layoutPreviewContent(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	p := th.Palette
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return previewRow(gtx, []color.NRGBA{p.HeaderBg}, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				previewText(th, config.SectionMenu, "main.asm  ", p.Text, font.SemiBold),
				previewText(th, config.SectionMenu, "saved", p.TextMuted, font.Normal))
		})
	})}
	for i, spans := range previewLines() {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			backgrounds := []color.NRGBA{p.EditorBg}
			switch i {
			case previewCaret:
				backgrounds = append(backgrounds, p.ActiveLineBg)
			case previewStopped:
				backgrounds = append(backgrounds, p.ActiveRIPBg)
			}
			return previewRow(gtx, backgrounds, func(gtx layout.Context) layout.Dimensions {
				return layoutPreviewLine(gtx, th, i, spans)
			})
		}))
	}
	rows = append(rows,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return previewRow(gtx, []color.NRGBA{p.PanelBg}, func(gtx layout.Context) layout.Dimensions {
				return components.Flow(gtx, unit.Dp(8),
					previewLabel(th, config.SectionRegisters, "RAX 0x3c", p.RegChanged, font.Bold),
					previewLabel(th, config.SectionRegisters, "RBX 0x0", p.Text, font.Normal),
					previewFlag(th, "ZF", p.FlagOnBg, p.FlagOnFg),
					previewFlag(th, "CF", p.FlagOffBg, p.FlagOffFg))
			})
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func layoutPreviewLine(gtx layout.Context, th *uitheme.ResolvedTheme, line int, spans []previewSpan) layout.Dimensions {
	p := th.Palette
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			side := gtx.Dp(unit.Dp(8))
			if line == previewBreakpoint {
				paint.FillShape(gtx.Ops, p.BreakpointDot, clip.Ellipse{Max: image.Pt(side, side)}.Op(gtx.Ops))
			}
			return layout.Dimensions{Size: image.Pt(side, side)}
		}),
		previewText(th, config.SectionEditor, fmt.Sprintf(" %d  ", line+1), p.LineNum, font.Normal),
	}
	for _, span := range spans {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			col, weight, style := previewSpanStyle(p, span.kind)
			l := th.Label(config.SectionEditor, weight, span.text)
			l.Color, l.Font.Style, l.MaxLines = col, style, 1
			if span.kind != lang.TokenString {
				return l.Layout(gtx)
			}
			// The string stands for selected text.
			return layout.Background{}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return fillMinRect(gtx, p.SelectionBg)
			}, l.Layout)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// previewRow draws content over backgrounds, the lowest first, across the width.
func previewRow(gtx layout.Context, backgrounds []color.NRGBA, content layout.Widget) layout.Dimensions {
	width := gtx.Constraints.Max.X
	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints.Min = image.Point{}
	dims := layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(inner, content)
	call := macro.Stop()

	size := image.Pt(width, dims.Size.Y)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	for _, bg := range backgrounds {
		paint.Fill(gtx.Ops, bg)
	}
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: size}
}

func previewLabel(th *uitheme.ResolvedTheme, sec config.FontSection, text string, col color.NRGBA, weight font.Weight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := th.Label(sec, weight, text)
		l.Color, l.MaxLines = col, 1
		return l.Layout(gtx)
	}
}

func previewText(th *uitheme.ResolvedTheme, sec config.FontSection, text string, col color.NRGBA, weight font.Weight) layout.FlexChild {
	return layout.Rigid(previewLabel(th, sec, text, col, weight))
}

func previewFlag(th *uitheme.ResolvedTheme, name string, bg, fg color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, bg)
		}, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, previewLabel(th, config.SectionRegisters, name, fg, font.Bold))
		})
	}
}
