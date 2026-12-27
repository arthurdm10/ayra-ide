package components

import (
	"image"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// menuRig shows a ContextMenu in a 300 x 300 area.
type menuRig struct {
	menu   ContextMenu
	router input.Router
	ops    op.Ops
	th     *uitheme.ResolvedTheme
}

func newMenuRig(at image.Point) *menuRig {
	r := &menuRig{th: uitheme.Resolve(config.DefaultConfig(), "", uitheme.NewFontRegistry())}
	r.menu.Show(at, []MenuItem{{ID: "open", Label: "Open"}, {ID: "rename", Label: "Rename…"}, {ID: "delete", Label: "Delete", Danger: true}})
	r.frame()
	r.frame()
	return r
}

func (r *menuRig) frame() (string, bool) {
	r.ops.Reset()
	gtx := layout.Context{
		Ops: &r.ops, Source: r.router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(300, 300)},
	}
	id, ok := r.menu.Update(gtx)
	r.menu.Layout(gtx, r.th, config.SectionWorkspace)
	r.router.Frame(gtx.Ops)
	return id, ok
}

func (r *menuRig) press(names ...key.Name) (string, bool) {
	for _, n := range names {
		r.router.Queue(key.Event{Name: n, State: key.Press}, key.Event{Name: n, State: key.Release})
	}
	return r.frame()
}

func (r *menuRig) click(at image.Point) (string, bool) {
	pos := f32.Pt(float32(at.X), float32(at.Y))
	ev := func(k pointer.Kind, b pointer.Buttons) event.Event {
		return pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: b, Position: pos}
	}
	r.router.Queue(ev(pointer.Move, 0), ev(pointer.Press, pointer.ButtonPrimary), ev(pointer.Release, 0))
	return r.frame()
}

func TestContextMenuKeys(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		keys []key.Name
		want string
	}{
		{"second item", []key.Name{key.NameDownArrow, key.NameReturn}, "rename"},
		{"up stops at the first", []key.Name{key.NameUpArrow, key.NameSpace}, "open"},
		{"end", []key.Name{key.NameEnd, key.NameDownArrow, key.NameEnter}, "delete"},
		{"home", []key.Name{key.NameEnd, key.NameHome, key.NameReturn}, "open"},
		{"tab closes", []key.Name{key.NameTab}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newMenuRig(image.Pt(10, 10))
			id, ok := r.press(tt.keys...)
			assert.Equal(t, tt.want, id)
			assert.Equal(t, tt.want != "", ok)
			assert.False(t, r.menu.IsOpen())
		})
	}
}

func TestContextMenuPointer(t *testing.T) {
	t.Parallel()
	r := newMenuRig(image.Pt(10, 10))
	id, ok := r.click(r.menu.bounds.Min.Add(image.Pt(20, r.menu.bounds.Dy()/2)))
	assert.True(t, ok)
	assert.Equal(t, "rename", id)
	assert.False(t, r.menu.IsOpen())

	r = newMenuRig(image.Pt(10, 10))
	id, ok = r.click(image.Pt(5, 290))
	assert.False(t, ok, "chose %q", id)
	assert.False(t, r.menu.IsOpen(), "a press outside closes the menu")
}

func TestContextMenuStaysInArea(t *testing.T) {
	t.Parallel()
	r := newMenuRig(image.Pt(10, 299))
	require.Positive(t, r.menu.bounds.Dy())
	assert.LessOrEqual(t, r.menu.bounds.Max.Y, 300)
	assert.Equal(t, 10, r.menu.bounds.Min.X)
}
