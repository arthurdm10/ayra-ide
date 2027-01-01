package config

import (
	"image/color"
	"math"
	"slices"
)

const (
	textContrast   = 4.5 // WCAG 2.2 AA, normal text
	markerContrast = 3.0 // WCAG 2.2 AA, graphical objects

	minTintAlpha   = 0x20 // below this a tint can hardly be seen
	tintAlphaStep  = 8
	contrastRounds = 3

	// tutorialLayer stands for Palette.TutorialHighlight, which is derived from
	// the accent and has no palette key.
	tutorialLayer = "tutorial_highlight"
)

// contrastRule lists the backgrounds that a color must stay readable on. Each
// background is a stack of palette keys, the lowest first.
type contrastRule struct {
	key         string
	text        bool // needs textContrast instead of markerContrast
	backgrounds [][]string
}

var (
	onChrome     = [][]string{{"bg"}, {"panel_bg"}, {"header_bg"}} // headers become bg when panels are dimmed
	onSource     = [][]string{{"editor_bg"}, {"editor_bg", "active_line_bg"}}
	onListing    = slices.Concat(onChrome, [][]string{{"panel_bg", "active_line_bg"}})
	onStopped    = [][]string{{"editor_bg", "active_rip_bg"}, {"editor_bg", "active_line_bg", "active_rip_bg"}}
	onEverything = slices.Concat(onChrome, onSource)
	onCode       = slices.Concat(onSource, onListing) // the editor, and the instructions of the Disassembly tab
)

// contrastRules is what the built-in themes are tested against and what
// ImproveContrast works towards. Accent and status colors on bg also cover bg
// drawn on them, as in a filled button: the ratio is the same both ways.
// Their order is the order of repair.
var contrastRules = []contrastRule{
	{"accent", true, onChrome},
	{"success", true, onChrome},
	{"warning", true, onCode},
	{"warning", false, onStopped},
	{"danger", true, onChrome},
	{"danger", false, slices.Concat(onSource, onStopped)},
	{"text", true, slices.Concat(onEverything, [][]string{
		{"editor_bg", "selection_bg"},
		{"panel_bg", "selection_bg"},
		{"editor_bg", "active_rip_bg"},
		{"editor_bg", tutorialLayer},
	})},
	{"text_muted", true, onChrome},
	{"text_muted", false, onSource}, // outline of the occurrences of a word
	{"line_num", true, [][]string{{"editor_bg"}}},
	{"reg_changed", true, onChrome},
	{"flag_on_fg", true, [][]string{{"panel_bg", "flag_on_bg"}}},
	{"flag_off_fg", true, [][]string{{"panel_bg"}}},
	{"breakpoint_dot", false, slices.Concat(onSource, onStopped)},
	{"focus_ring", false, slices.Concat(onChrome, [][]string{{"editor_bg"}})},
	{"mnemonic", true, onCode},
	{"register", true, onCode},
	{"directive", true, onCode},
	{"label", true, onCode},
	{"number", true, onCode},
	{"string", true, onCode},
	{"comment", true, onCode},
}

func (r contrastRule) min() float64 {
	if r.text {
		return textContrast
	}
	return markerContrast
}

// linearChannel holds the linear light of every sRGB channel value: the fixer
// asks for it often enough that math.Pow would dominate a theme scan.
var linearChannel = func() (t [256]float64) {
	for i := range t {
		v := float64(i) / 255.0
		if v <= 0.04045 {
			t[i] = v / 12.92
		} else {
			t[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return t
}()

func relativeLuminance(c color.NRGBA) float64 {
	return 0.2126*linearChannel[c.R] + 0.7152*linearChannel[c.G] + 0.0722*linearChannel[c.B]
}

func contrastRatio(a, b color.NRGBA) float64 {
	l1, l2 := relativeLuminance(a), relativeLuminance(b)
	return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

// mix blends a towards b: t is 0 for a and 1 for b. The result is opaque.
func mix(a, b color.NRGBA, t float64) color.NRGBA {
	blend := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x)*(1-t) + float64(y)*t))
	}
	return color.NRGBA{R: blend(a.R, b.R), G: blend(a.G, b.G), B: blend(a.B, b.B), A: 0xff}
}

// over returns the opaque color seen when fg is painted on bg.
func over(fg, bg color.NRGBA) color.NRGBA {
	return mix(bg, fg, float64(fg.A)/255.0)
}

// ThinTint returns the most transparent color that turns bg into what the contrast
// rules expect of tint on bg. It is for a tint that is painted over things on bg
// that must stay visible. The GPU mixes linear light, unlike the rules, and would
// make a translucent tint brighter than they allow for. A tint that would have to
// be more opaque for that, as on a light bg, is returned unchanged.
func ThinTint(tint, bg color.NRGBA) color.NRGBA {
	seen := over(tint, bg)
	from := [3]float64{linearChannel[bg.R], linearChannel[bg.G], linearChannel[bg.B]}
	to := [3]float64{linearChannel[seen.R], linearChannel[seen.G], linearChannel[seen.B]}
	alpha := 0.0
	for i := range to {
		switch {
		case to[i] > from[i]:
			alpha = max(alpha, (to[i]-from[i])/(1-from[i]))
		case to[i] < from[i]:
			alpha = max(alpha, 1-to[i]/from[i])
		}
	}
	a := max(math.Ceil(alpha*255), 1)
	if a >= float64(tint.A) {
		return tint
	}
	channel := func(i int) uint8 {
		c := min(max(from[i]+(to[i]-from[i])*255/a, 0), 1)
		if c <= 0.0031308 {
			return uint8(math.Round(c * 12.92 * 255))
		}
		return uint8(math.Round((1.055*math.Pow(c, 1/2.4) - 0.055) * 255))
	}
	return color.NRGBA{R: channel(0), G: channel(1), B: channel(2), A: uint8(a)}
}

func flattenLayers(p *Palette, layers []string) color.NRGBA {
	c := *p.tokenPtr(layers[0])
	for _, key := range layers[1:] {
		if key == tutorialLayer {
			c = over(p.TutorialHighlight(), c)
		} else {
			c = over(*p.tokenPtr(key), c)
		}
	}
	return c
}

// culprit returns the palette key to change so that r passes on layers: the top
// tint when making it more transparent is enough, else the color itself. It
// returns "" when r already passes.
func (r contrastRule) culprit(p *Palette, layers []string) string {
	fg := *p.tokenPtr(r.key)
	if contrastRatio(fg, flattenLayers(p, layers)) >= r.min() {
		return ""
	}
	top := len(layers) - 1
	if top > 0 && layers[top] != tutorialLayer {
		if tint := *p.tokenPtr(layers[top]); tint.A > minTintAlpha {
			tint.A = minTintAlpha
			if contrastRatio(fg, over(tint, flattenLayers(p, layers[:top]))) >= r.min() {
				return layers[top]
			}
		}
	}
	return r.key
}

// ContrastIssues returns the keys of the colors that make p hard to read, in
// the order of PaletteKeys. It is empty for every built-in theme.
func ContrastIssues(p Palette) []string {
	found := make(map[string]bool)
	for _, r := range contrastRules {
		for _, layers := range r.backgrounds {
			if key := r.culprit(&p, layers); key != "" {
				found[key] = true
			}
		}
	}
	var out []string
	for _, key := range paletteKeys {
		if found[key] {
			out = append(out, key)
		}
	}
	return out
}

// ImproveContrast returns p with its hard-to-read colors made lighter or darker
// by as little as possible, and the keys that are still hard to read: no color
// suits backgrounds that differ too much. Hues are kept, and a theme without
// ContrastIssues is returned unchanged.
func ImproveContrast(p Palette) (Palette, []string) {
	for range contrastRounds { // changing one color can affect the pairs of another
		if len(ContrastIssues(p)) == 0 {
			break
		}
		for _, r := range contrastRules {
			for _, layers := range r.backgrounds {
				fadeTint(&p, r, layers)
			}
		}
		for _, r := range contrastRules {
			fixForeground(&p, r.key)
		}
	}
	return p, ContrastIssues(p)
}

// fadeTint makes the top tint of layers more transparent while it is what makes
// r fail.
func fadeTint(p *Palette, r contrastRule, layers []string) {
	for {
		key := r.culprit(p, layers)
		if key == "" || key == r.key {
			return
		}
		tint := p.tokenPtr(key) // above minTintAlpha, or culprit would not name it
		tint.A = max(tint.A, minTintAlpha+tintAlphaStep) - tintAlphaStep
	}
}

// fixForeground moves the color of key towards white or black by the smallest
// step that passes every rule for it, or else by the step that comes closest.
func fixForeground(p *Palette, key string) {
	type need struct {
		bg  color.NRGBA
		min float64
	}
	var needs []need
	for _, r := range contrastRules {
		if r.key != key {
			continue
		}
		for _, layers := range r.backgrounds {
			needs = append(needs, need{flattenLayers(p, layers), r.min()})
		}
	}
	// score is at least 1 when c passes everywhere.
	score := func(c color.NRGBA) float64 {
		worst := math.Inf(1)
		for _, n := range needs {
			worst = min(worst, contrastRatio(c, n.bg)/n.min)
		}
		return worst
	}

	target := p.tokenPtr(key)
	start := *target
	best, bestScore := start, score(start)
	white, black := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, color.NRGBA{A: 0xff}
	for i := 1; i <= 0xff && bestScore < 1; i++ {
		for _, end := range []color.NRGBA{white, black} {
			c := mix(start, end, float64(i)/0xff)
			if s := score(c); s > bestScore {
				best, bestScore = c, s
			}
		}
	}
	*target = best
}
