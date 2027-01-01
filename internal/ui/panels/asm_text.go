package panels

import (
	"image"
	"image/color"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"

	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// maxInsnTokens is how many instruction texts insnTokens remembers. It must
// exceed the lines that all views show at once.
const maxInsnTokens = 4096

// tokenColor returns the color of a kind of token, and plain for text of none.
func tokenColor(p *config.Palette, kind lang.TokenKind, plain color.NRGBA) color.NRGBA {
	switch kind {
	case lang.TokenMnemonic:
		return p.Mnemonic
	case lang.TokenUnusualMnemonic:
		return p.Warning
	case lang.TokenRegister:
		return p.Register
	case lang.TokenDirective:
		return p.Directive
	case lang.TokenLabel:
		return p.Label
	case lang.TokenNumber:
		return p.Number
	case lang.TokenString:
		return p.String
	case lang.TokenComment:
		return p.Comment
	default:
		return plain
	}
}

// insnColored reports whether an instruction of the file info describes is drawn
// in the syntax colors. Those are for x86 only: in ARM code "#" starts no
// comment. The current instruction is plain, as no theme keeps all of them
// readable on its background.
func insnColored(info *toolchain.ELFInfo, current bool) bool {
	return !current && (info == nil || info.Machine == "EM_X86_64" || info.Machine == "EM_386")
}

// insnTokens returns the tokens of an instruction as a disassembler prints it.
// They are remembered by text, so that a frame does not scan what it showed
// before.
func (s *Shell) insnTokens(txt string) []lang.Token {
	tokens, ok := s.insnTokenCache[txt]
	if !ok {
		if s.insnTokenCache == nil {
			s.insnTokenCache = make(map[string][]lang.Token)
		} else if len(s.insnTokenCache) >= maxInsnTokens {
			clear(s.insnTokenCache)
		}
		tokens = lang.TokenizeDisasm(txt)
		s.insnTokenCache[txt] = tokens
	}
	return tokens
}

// tokenAt returns the kind of the token at rune, 0 for none, and tokens without
// those that end before it.
func tokenAt(tokens []lang.Token, rune int) (lang.TokenKind, []lang.Token) {
	for len(tokens) > 0 && tokens[0].End <= rune {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 || rune < tokens[0].Start {
		return 0, tokens
	}
	return tokens[0].Kind, tokens
}

// layoutTokens draws l, a label of one line, with its tokens in their colors and
// the rest in its own. It takes the space that l takes. The text is shaped as a
// whole: a label for each token would cost a multiple of that, and each would be
// cut on its own.
func layoutTokens(gtx layout.Context, p *config.Palette, l material.LabelStyle, tokens []lang.Token) layout.Dimensions {
	if len(tokens) == 0 {
		return l.Layout(gtx)
	}
	cs := gtx.Constraints
	l.Shaper.LayoutString(text.Parameters{
		Font:            l.Font,
		PxPerEm:         fixed.I(gtx.Sp(l.TextSize)),
		MaxLines:        1,
		Truncator:       l.Truncator,
		Alignment:       l.Alignment,
		WrapPolicy:      l.WrapPolicy,
		MaxWidth:        cs.Max.X,
		MinWidth:        cs.Min.X,
		Locale:          gtx.Locale,
		LineHeight:      fixed.I(gtx.Sp(l.LineHeight)),
		LineHeightScale: l.LineHeightScale,
	}, l.Text)

	// Glyphs may reach a little out of the space they take.
	over := gtx.Dp(unit.Dp(2))
	defer clip.Rect{Min: image.Pt(-over, -over), Max: cs.Max.Add(image.Pt(over, over))}.Push(gtx.Ops).Pop()
	semantic.LabelOp(l.Text).Add(gtx.Ops) // in the clip area, which it names

	var (
		buf      [32]text.Glyph
		run      = buf[:0] // glyphs of one color that are not painted yet
		runColor color.NRGBA
		bounds   image.Rectangle
		baseline int
		pos      int // in runes
	)
	flush := func() {
		if len(run) == 0 {
			return
		}
		at := f32.Pt(float32(run[0].X)/64, float32(run[0].Y))
		defer op.Affine(f32.AffineId().Offset(at)).Push(gtx.Ops).Pop()
		outline := clip.Outline{Path: l.Shaper.Shape(run)}.Op().Push(gtx.Ops)
		paint.ColorOp{Color: runColor}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		outline.Pop()
		if call := l.Shaper.Bitmaps(run); call != (op.CallOp{}) {
			call.Add(gtx.Ops)
		}
		run = run[:0]
	}
	for first := true; ; first = false {
		g, ok := l.Shaper.NextGlyph()
		if !ok {
			break
		}
		box := image.Rect(g.X.Floor(), int(g.Y)-g.Ascent.Ceil(), (g.X + g.Advance).Ceil(), int(g.Y)+g.Descent.Ceil())
		if first {
			bounds, baseline = box, int(g.Y)
		}
		bounds.Min.X, bounds.Min.Y = min(bounds.Min.X, box.Min.X), min(bounds.Min.Y, box.Min.Y)
		bounds.Max.X, bounds.Max.Y = max(bounds.Max.X, box.Max.X), max(bounds.Max.Y, box.Max.Y)

		c := l.Color
		if g.Flags&text.FlagTruncator == 0 {
			var kind lang.TokenKind
			kind, tokens = tokenAt(tokens, pos)
			c = tokenColor(p, kind, l.Color)
		}
		if c != runColor || len(run) == cap(run) {
			flush()
			runColor = c
		}
		run = append(run, g)
		if g.Flags&text.FlagClusterBreak != 0 {
			pos += int(g.Runes)
		}
	}
	flush()
	size := cs.Constrain(bounds.Size())
	return layout.Dimensions{Size: size, Baseline: size.Y - baseline}
}
