package panels

import (
	"image"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"github.com/oligo/gvcode/gutter"
)

type diagMark struct {
	severity toolchain.Severity
	messages []string
}

// DiagnosticGutter renders non-color-distinguishable build diagnostic icons
// (✕ for errors, ▲ for warnings) in a column to the left of the breakpoint
// gutter and provides hover tooltips listing the line's messages.
type DiagnosticGutter struct {
	th    *uitheme.ResolvedTheme
	marks map[int]diagMark // 0-based line -> combined severity and messages
}

var _ gutter.InteractiveGutter = (*DiagnosticGutter)(nil)

// NewDiagnosticGutter constructs a DiagnosticGutter styled from th.
func NewDiagnosticGutter(th *uitheme.ResolvedTheme) *DiagnosticGutter {
	return &DiagnosticGutter{th: th}
}

// SetTheme updates the resolved theme used to draw error and warning markers.
func (g *DiagnosticGutter) SetTheme(th *uitheme.ResolvedTheme) {
	g.th = th
}

// SetDiagnostics rebuilds the per-line marker table for docID from diags.
// When a line carries both errors and warnings, error severity wins while all
// messages are kept in order for hover text.
func (g *DiagnosticGutter) SetDiagnostics(diags []app.Diagnostic, docID string) {
	if docID == "" || len(diags) == 0 {
		g.marks = nil
		return
	}
	var marks map[int]diagMark
	for _, d := range diags {
		if d.DocID != docID || d.Line < 1 {
			continue
		}
		if marks == nil {
			marks = make(map[int]diagMark)
		}
		line0 := d.Line - 1
		m := marks[line0]
		if m.severity == 0 || d.Severity == toolchain.SeverityError {
			m.severity = d.Severity
		}
		if d.Message != "" {
			m.messages = append(m.messages, d.Message)
		}
		marks[line0] = m
	}
	g.marks = marks
}

// worstIn returns the highest severity among the 0-based lines first to last, or
// 0 when they have no diagnostics.
func (g *DiagnosticGutter) worstIn(first, last int) toolchain.Severity {
	var worst toolchain.Severity
	for line, m := range g.marks {
		if line < first || line > last {
			continue
		}
		if m.severity == toolchain.SeverityError {
			return m.severity
		}
		worst = m.severity
	}
	return worst
}

// ID returns the unique gvcode gutter provider identifier.
func (g *DiagnosticGutter) ID() string { return "asm-diagnostics" }

// Priority places the diagnostic gutter to the left of the breakpoint column
// (higher priority sits further from the editor text).
func (g *DiagnosticGutter) Priority() int { return 250 }

// Width returns the horizontal gutter width; the Gio metric applies the UI scale.
func (g *DiagnosticGutter) Width(_ layout.Context, _ *text.Shaper, _ text.Parameters, _ int) unit.Dp {
	return unit.Dp(11)
}

// HandleClick always returns false because diagnostic markers are informational.
func (g *DiagnosticGutter) HandleClick(_ int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	return false
}

// HandleHover returns the hovered 0-based line's diagnostic messages joined by
// newlines, or nil when the line has no diagnostics.
func (g *DiagnosticGutter) HandleHover(line int) *gutter.HoverInfo {
	if line < 0 || len(g.marks) == 0 {
		return nil
	}
	m, ok := g.marks[line]
	if !ok || len(m.messages) == 0 {
		return nil
	}
	return &gutter.HoverInfo{Text: strings.Join(m.messages, "\n")}
}

// Layout draws an error ✕ or warning ▲ icon aligned to each visible paragraph
// baseline that carries a diagnostic.
func (g *DiagnosticGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	w := gtx.Constraints.Max.X
	h := gtx.Constraints.Max.Y
	if g.th == nil || len(g.marks) == 0 {
		return layout.Dimensions{Size: image.Pt(w, h)}
	}

	cx := float32(w) * 0.5
	p := g.th.Palette
	half := float32(gtx.Dp(unit.Dp(3.8)))
	strokeW := max(float32(gtx.Dp(unit.Dp(1.5))), 1.5)

	for _, para := range ctx.Paragraphs {
		m, ok := g.marks[para.Index]
		if !ok {
			continue
		}
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		baselineY := float32(para.StartY - ctx.Viewport.Min.Y)
		cy := baselineY - (ascent-descent)*0.45

		if m.severity == toolchain.SeverityError {
			var path clip.Path
			path.Begin(gtx.Ops)
			path.MoveTo(f32.Pt(cx-half, cy-half))
			path.LineTo(f32.Pt(cx+half, cy+half))
			path.MoveTo(f32.Pt(cx+half, cy-half))
			path.LineTo(f32.Pt(cx-half, cy+half))
			paint.FillShape(gtx.Ops, p.Danger, clip.Stroke{Path: path.End(), Width: strokeW}.Op())
			continue
		}

		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(cx, cy-half))
		path.LineTo(f32.Pt(cx+half, cy+half))
		path.LineTo(f32.Pt(cx-half, cy+half))
		path.Close()
		paint.FillShape(gtx.Ops, p.Warning, clip.Outline{Path: path.End()}.Op())
	}

	return layout.Dimensions{Size: image.Pt(w, h)}
}
