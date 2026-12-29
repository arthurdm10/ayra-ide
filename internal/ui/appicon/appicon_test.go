package appicon

import (
	"image"
	"image/color"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToolbarImage(t *testing.T) {
	img := ToolbarImage()
	require.NotNil(t, img)
	assert.Equal(t, image.Rect(0, 0, 128, 128), img.Bounds())

	// Rounded tile corners must be transparent; center must be opaque.
	for _, pt := range []image.Point{{0, 0}, {127, 0}, {0, 127}, {127, 127}} {
		assert.Zero(t, img.NRGBAAt(pt.X, pt.Y).A, "corner %v should be transparent", pt)
	}
	assert.Equal(t, uint8(255), img.NRGBAAt(64, 64).A)
}

func TestWindowIcons(t *testing.T) {
	icons := WindowIcons()
	require.Len(t, icons, 2)
	assert.Equal(t, image.Rect(0, 0, 48, 48), icons[0].Bounds())
	assert.Equal(t, image.Rect(0, 0, 128, 128), icons[1].Bounds())
}

func TestEncodeNetWMIcon(t *testing.T) {
	assert.Nil(t, EncodeNetWMIcon(nil))
	assert.Nil(t, EncodeNetWMIcon([]*image.NRGBA{nil, image.NewNRGBA(image.Rectangle{})}))

	img2x1 := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img2x1.SetNRGBA(0, 0, color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xAA})
	img2x1.SetNRGBA(1, 0, color.NRGBA{R: 0x44, G: 0x55, B: 0x66, A: 0xFF})

	img1x1 := image.NewNRGBA(image.Rect(5, 7, 6, 8))
	img1x1.SetNRGBA(5, 7, color.NRGBA{R: 0xAB, G: 0xCD, B: 0xEF, A: 0x80})

	got := EncodeNetWMIcon([]*image.NRGBA{nil, img2x1, image.NewNRGBA(image.Rectangle{}), img1x1})
	want := []uint32{
		2, 1, 0xAA112233, 0xFF445566,
		1, 1, 0x80ABCDEF,
	}
	assert.Equal(t, want, got)
}
