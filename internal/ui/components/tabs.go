package components

import (
	"image"
	"image/color"
	"maps"
	"math"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// TabActionKind identifies a user interaction emitted by TabBar.Layout.
type TabActionKind uint8

const (
	// TabNone indicates no tab button was activated during the current frame.
	TabNone TabActionKind = iota
	// TabSelect indicates the user activated a tab to make it active.
	TabSelect
	// TabClose indicates the user clicked a tab's close button.
	TabClose
	// TabNew indicates the user clicked the trailing new-tab (+) button.
	TabNew
)

// TabAction reports the tab interaction triggered during the current frame.
// ID is populated for TabSelect and TabClose actions and empty otherwise.
type TabAction struct {
	Kind TabActionKind
	ID   string
}

// TabItem describes one editor tab rendered by TabBar.
type TabItem struct {
	ID      string
	Title   string
	Dirty   bool
	Active  bool
	IsEntry bool
}

type tabButtons struct {
	selectBtn widget.Clickable
	closeBtn  widget.Clickable
}

// TabBar renders a horizontal scrollable strip of editor tabs with active
// accent indicators, dirty markers, entry badges, per-tab close buttons, and a
// trailing new-tab button. A zero-value TabBar is ready for use.
type TabBar struct {
	list   layout.List
	btns   map[string]*tabButtons
	newBtn widget.Clickable
	reveal string // tab to scroll into view at the next Layout
}

// NewTabBar creates a TabBar configured for horizontal tab scrolling.
func NewTabBar() *TabBar {
	return &TabBar{
		list: layout.List{Axis: layout.Horizontal},
		btns: make(map[string]*tabButtons),
	}
}

// Reveal makes the next Layout scroll the tab with id into view, if it is there.
func (tb *TabBar) Reveal(id string) { tb.reveal = id }

// scrollToReveal does what Reveal asked for. A tab at either end of the visible
// range may be cut, so it is scrolled to as well.
func (tb *TabBar) scrollToReveal(items []TabItem) {
	if tb.reveal == "" {
		return
	}
	i := slices.IndexFunc(items, func(it TabItem) bool { return it.ID == tb.reveal })
	tb.reveal = ""
	if pos := tb.list.Position; i >= 0 && (i <= pos.First || i >= pos.First+pos.Count-1) {
		tb.list.ScrollTo(i)
	}
}

// Layout renders items as a full-width horizontal tab strip styled from th and
// config.SectionWorkspace, returning the bar's dimensions and any user action
// triggered during this frame. Per-tab button state for IDs no longer present
// in items is pruned each frame to prevent state leaks.
func (tb *TabBar) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, items []TabItem) (layout.Dimensions, TabAction) {
	tb.list.Axis = layout.Horizontal
	tb.scrollToReveal(items)
	if tb.btns == nil {
		tb.btns = make(map[string]*tabButtons, len(items))
	}

	activeIDs := make(map[string]struct{}, len(items))
	for _, item := range items {
		activeIDs[item.ID] = struct{}{}
		if _, ok := tb.btns[item.ID]; !ok {
			tb.btns[item.ID] = &tabButtons{}
		}
	}
	maps.DeleteFunc(tb.btns, func(id string, _ *tabButtons) bool {
		_, ok := activeIDs[id]
		return !ok
	})

	// Poll all button clicks before layout so close always takes precedence over
	// select and no stale click events remain queued for the next frame.
	var action TabAction
	for _, item := range items {
		b := tb.btns[item.ID]
		closed := b.closeBtn.Clicked(gtx)
		selected := b.selectBtn.Clicked(gtx)
		if action.Kind == TabNone {
			if closed {
				action = TabAction{Kind: TabClose, ID: item.ID}
			} else if selected {
				action = TabAction{Kind: TabSelect, ID: item.ID}
			}
		}
	}
	if tb.newBtn.Clicked(gtx) && action.Kind == TabNone {
		action = TabAction{Kind: TabNew}
	}

	p := th.Palette
	dims := layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
			paint.ColorOp{Color: p.HeaderBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}

			// Measure the trailing "+" button first so every tab fills the full
			// bar height seamlessly with no HeaderBg gaps above or below tabs.
			newMacro := op.Record(gtx.Ops)
			newGtx := gtx
			newGtx.Constraints.Min = image.Point{}
			newDims := layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(newGtx, func(gtx layout.Context) layout.Dimensions {
				return CompactIconButton(gtx, th, config.SectionWorkspace, &tb.newBtn, IconAdd, "New tab", p.Accent, false)
			})
			newCall := newMacro.Stop()

			rowH := newDims.Size.Y

			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = max(gtx.Constraints.Min.Y, rowH)
					return tb.list.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
						gtx.Constraints.Min.Y = max(gtx.Constraints.Min.Y, rowH)
						return tb.layoutTab(gtx, th, items[i], tb.btns[items[i].ID])
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					newCall.Add(gtx.Ops)
					return newDims
				}),
			)
		},
	)

	return dims, action
}

func (tb *TabBar) layoutTab(gtx layout.Context, th *uitheme.ResolvedTheme, item TabItem, b *tabButtons) layout.Dimensions {
	p := th.Palette
	tabBg := p.HeaderBg
	titleColor := p.TextMuted
	titleWeight := font.Normal
	if item.Active {
		tabBg = p.EditorBg
		titleColor = p.Text
		titleWeight = font.SemiBold
	} else if b.selectBtn.Hovered() || b.closeBtn.Hovered() {
		tabBg = adjustHover(p.HeaderBg, p.Dark, hoverContrastDelta)
	}

	tabMinY := gtx.Constraints.Min.Y
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			sz := gtx.Constraints.Min
			if sz.X <= 0 || sz.Y <= 0 {
				return layout.Dimensions{Size: sz}
			}
			bgStack := clip.Rect{Max: sz}.Push(gtx.Ops)
			paint.ColorOp{Color: tabBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)

			if item.Active {
				barH := min(max(gtx.Dp(unit.Dp(2)), 2), sz.Y)
				accentStack := clip.Rect{Max: image.Pt(sz.X, barH)}.Push(gtx.Ops)
				paint.ColorOp{Color: p.Accent}.Add(gtx.Ops)
				paint.PaintOp{}.Add(gtx.Ops)
				accentStack.Pop()
			}

			// Vertical hairline divider on the trailing edge of the tab.
			divW := min(max(gtx.Dp(unit.Dp(1)), 1), sz.X)
			divStack := clip.Rect(image.Rect(sz.X-divW, 0, sz.X, sz.Y)).Push(gtx.Ops)
			paint.ColorOp{Color: p.Border}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			divStack.Pop()

			if gtx.Focused(&b.selectBtn) {
				strokeInsetRoundedBox(gtx.Ops, sz, 0, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
			}

			bgStack.Pop()
			return layout.Dimensions{Size: sz}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = max(gtx.Constraints.Min.Y, tabMinY)
					return b.selectBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.Y = 0
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if !item.Dirty {
											return layout.Dimensions{}
										}
										return layout.Inset{Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return DrawIcon(gtx, IconDirtyDot, th.Section(config.SectionWorkspace).Size*0.65, p.Warning)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := th.Label(config.SectionWorkspace, titleWeight, item.Title)
										l.Color = titleColor
										return l.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if !item.IsEntry {
											return layout.Dimensions{}
										}
										return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return Pill(gtx, th, config.SectionWorkspace, "ENTRY", p.Accent, p.Bg)
										})
									}),
								)
							})
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layoutTabCloseButton(gtx, th, &b.closeBtn, tabBg)
					})
				}),
			)
		},
	)
}

func layoutTabCloseButton(gtx layout.Context, th *uitheme.ResolvedTheme, btn *widget.Clickable, tabBg color.NRGBA) layout.Dimensions {
	p := th.Palette
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		fg := p.TextMuted
		if btn.Hovered() {
			fg = p.Text
		}
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				r := gtx.Dp(unit.Dp(3))
				if btn.Hovered() {
					fillRoundedBox(gtx.Ops, sz, r, adjustHover(tabBg, p.Dark, hoverContrastDelta))
				}
				if gtx.Focused(btn) {
					strokeInsetRoundedBox(gtx.Ops, sz, r, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(5), Right: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return DrawIcon(gtx, IconClose, th.Section(config.SectionWorkspace).Size*0.95, fg)
				})
			},
		)
	})
}
