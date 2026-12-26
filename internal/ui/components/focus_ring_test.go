package components

import (
	"image/color"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func contrast(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		ch := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(c.R) + 0.7152*ch(c.G) + 0.0722*ch(c.B)
	}
	l1, l2 := lum(a), lum(b)
	return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

// The focus ring of a button must stand out from what it touches on its inner
// side, and on a filled button the fill must stand out from that too.
func TestFocusedButtonRingIsVisible(t *testing.T) {
	t.Parallel()
	for _, id := range config.ListThemes("") {
		p := resolveTestTheme(id, 1).Palette
		for _, accent := range []color.NRGBA{p.Accent, p.Success, p.Warning, p.Danger} {
			for _, filled := range []bool{false, true} {
				for _, hovered := range []bool{false, true} {
					c := compactButtonColors(p, accent, filled, hovered, true)
					inner := c.bg
					if c.band.A != 0 {
						inner = c.band
						assert.GreaterOrEqual(t, contrast(c.band, c.bg), float64(3), "%s filled=%v hovered=%v: band against fill", id, filled, hovered)
					}
					assert.GreaterOrEqual(t, contrast(c.border, inner), float64(3), "%s filled=%v hovered=%v: ring against what is inside it", id, filled, hovered)
				}
			}
		}
	}
}
