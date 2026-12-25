package config

import (
	"image/color"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Machado, Oliveira & Fernandes 2009, severity 1.0, applied to linear RGB.
var cvdMatrices = map[string][3][3]float64{
	"protanopia":   {{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}},
	"deuteranopia": {{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}},
	"tritanopia":   {{1.255528, -0.076749, -0.178779}, {-0.078411, 0.930809, 0.147602}, {0.004733, 0.691367, 0.303900}},
}

func srgbToLinear(b uint8) float64 {
	v := float64(b) / 255.0
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSRGB(v float64) uint8 {
	v = math.Max(0, math.Min(1, v))
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return uint8(math.Round(v * 255))
}

// simulateCVD maps c through m in linear RGB and returns the result as an
// opaque sRGB color.
func simulateCVD(c color.NRGBA, m [3][3]float64) color.NRGBA {
	in := [3]float64{srgbToLinear(c.R), srgbToLinear(c.G), srgbToLinear(c.B)}
	var out [3]uint8
	for i := range out {
		out[i] = linearToSRGB(m[i][0]*in[0] + m[i][1]*in[1] + m[i][2]*in[2])
	}
	return color.NRGBA{R: out[0], G: out[1], B: out[2], A: 0xff}
}

// deltaE76 is the CIE76 color difference between two sRGB colors (D65).
func deltaE76(a, b color.NRGBA) float64 {
	la, lb := toLab(a), toLab(b)
	dl, da, db := la[0]-lb[0], la[1]-lb[1], la[2]-lb[2]
	return math.Sqrt(dl*dl + da*da + db*db)
}

func toLab(c color.NRGBA) [3]float64 {
	r, g, b := srgbToLinear(c.R), srgbToLinear(c.G), srgbToLinear(c.B)
	x := (0.4124564*r + 0.3575761*g + 0.1804375*b) / 0.95047
	y := 0.2126729*r + 0.7151522*g + 0.0721750*b
	z := (0.0193339*r + 0.1191920*g + 0.9503041*b) / 1.08883
	f := func(t float64) float64 {
		if t > 216.0/24389.0 {
			return math.Cbrt(t)
		}
		return (24389.0/27.0*t + 16) / 116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return [3]float64{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

func TestSimulateCVDKeepsGrays(t *testing.T) {
	t.Parallel()

	gray := rgb(0x80, 0x80, 0x80)
	for name, m := range cvdMatrices {
		got := simulateCVD(gray, m)
		for _, d := range []int{int(got.R) - 0x80, int(got.G) - 0x80, int(got.B) - 0x80} {
			if !assert.InDelta(t, 0, d, 2, "%s: gray mapped to %s", name, FormatHexColor(got)) {
				break
			}
		}
	}
}

func TestCVDSafeThemeDistinguishable(t *testing.T) {
	t.Parallel()

	p, ok := BuiltinPalette("cvd-safe-dark")
	require.True(t, ok, `BuiltinPalette("cvd-safe-dark") returned false`)

	type pair struct {
		name string
		a, b color.NRGBA
	}
	pairs := []pair{
		{"Success/Danger", p.Success, p.Danger},
		{"Warning/Danger", p.Warning, p.Danger},
		{"Success/Warning", p.Success, p.Warning},
		{"BreakpointDot/ActiveRIPBg", p.BreakpointDot, over(p.ActiveRIPBg, p.EditorBg)},
		{"FlagOnBg/FlagOffBg", over(p.FlagOnBg, p.PanelBg), over(p.FlagOffBg, p.PanelBg)},
		{"RegChanged/Text", p.RegChanged, p.Text},
	}

	const minDeltaE = 20.0
	for name, m := range cvdMatrices {
		for _, pr := range pairs {
			de := deltaE76(simulateCVD(pr.a, m), simulateCVD(pr.b, m))
			assert.GreaterOrEqual(t, de, minDeltaE, "%s %s: ΔE (a=%s b=%s)", name, pr.name, FormatHexColor(pr.a), FormatHexColor(pr.b))
		}
	}
}
