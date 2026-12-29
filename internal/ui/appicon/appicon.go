// Package appicon provides the embedded Ayra IDE application icons decoded
// once for the in-app toolbar and X11 window-manager properties. It uses only
// the Go standard library so it remains testable without a display server.
package appicon

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/png"
	"sync"
)

//go:embed icons/ayra-ide-48.png
var png48 []byte

//go:embed icons/ayra-ide-128.png
var png128 []byte

var (
	icon48  = sync.OnceValue(func() *image.NRGBA { return decodeNRGBA(png48) })
	icon128 = sync.OnceValue(func() *image.NRGBA { return decodeNRGBA(png128) })
)

func decodeNRGBA(data []byte) *image.NRGBA {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		panic("appicon: corrupt embedded PNG: " + err.Error())
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba
	}
	bounds := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Src)
	return dst
}

// ToolbarImage returns the decoded 128×128 application icon for in-app toolbar
// rendering. Callers must not mutate the returned image.
func ToolbarImage() *image.NRGBA {
	return icon128()
}

// WindowIcons returns the decoded 48×48 and 128×128 application icons for
// desktop window-manager icon properties. Callers must not mutate the returned
// images.
func WindowIcons() []*image.NRGBA {
	return []*image.NRGBA{icon48(), icon128()}
}

// EncodeNetWMIcon encodes icons in the EWMH _NET_WM_ICON format: each icon is
// preceded by its width and height, followed by width*height row-major
// non-premultiplied ARGB words ((A<<24)|(R<<16)|(G<<8)|B). Nil or empty images
// are skipped.
func EncodeNetWMIcon(icons []*image.NRGBA) []uint32 {
	total := 0
	for _, img := range icons {
		if img == nil {
			continue
		}
		b := img.Bounds()
		if b.Empty() {
			continue
		}
		total += 2 + b.Dx()*b.Dy()
	}
	if total == 0 {
		return nil
	}

	out := make([]uint32, 0, total)
	for _, img := range icons {
		if img == nil {
			continue
		}
		b := img.Bounds()
		if b.Empty() {
			continue
		}
		out = append(out, uint32(b.Dx()), uint32(b.Dy()))
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				off := img.PixOffset(x, y)
				r := uint32(img.Pix[off])
				g := uint32(img.Pix[off+1])
				bl := uint32(img.Pix[off+2])
				a := uint32(img.Pix[off+3])
				out = append(out, (a<<24)|(r<<16)|(g<<8)|bl)
			}
		}
	}
	return out
}
