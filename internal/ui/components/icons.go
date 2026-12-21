package components

import (
	"image"
	"image/color"
	"sync"

	"asm-ide/internal/config"
	uitheme "asm-ide/internal/ui/theme"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

// IconID identifies a Material Design vector icon bundled from
// golang.org/x/exp/shiny/materialdesign/icons and rendered via Gio widget.Icon
// so UI chrome never depends on font glyph coverage.
type IconID uint8

// UI vector icons used across components and panels.
const (
	IconPlay IconID = iota
	IconDebug
	IconStop
	IconRefresh
	IconClose
	IconAdd
	IconRemove
	IconChevronLeft
	IconChevronRight
	IconTreeExpanded
	IconTreeCollapsed
	IconDirtyDot
	IconDelta
)

const maxCachedIcons = 512

type iconCacheKey struct {
	id  IconID
	px  int
	col color.NRGBA
}

var (
	iconCacheMu sync.Mutex
	iconCache   = make(map[iconCacheKey]*widget.Icon)
)

func iconBytes(id IconID) []byte {
	switch id {
	case IconPlay:
		return icons.AVPlayArrow
	case IconDebug:
		return icons.ActionBugReport
	case IconStop:
		return icons.AVStop
	case IconRefresh:
		return icons.NavigationRefresh
	case IconClose:
		return icons.NavigationClose
	case IconAdd:
		return icons.ContentAdd
	case IconRemove:
		return icons.ContentRemove
	case IconChevronLeft:
		return icons.NavigationChevronLeft
	case IconChevronRight:
		return icons.NavigationChevronRight
	case IconTreeExpanded:
		return icons.HardwareKeyboardArrowDown
	case IconTreeCollapsed:
		return icons.HardwareKeyboardArrowRight
	case IconDirtyDot:
		return icons.ImageBrightness1
	case IconDelta:
		return icons.ActionChangeHistory
	default:
		return icons.NavigationClose
	}
}

func sectionIconSize(th *uitheme.ResolvedTheme, sec config.FontSection) unit.Dp {
	return unit.Dp(float32(th.Section(sec).LineHeight))
}

// DrawIcon renders the vector icon id at size tinted with col. Access to the
// underlying widget.Icon instances is synchronized and keyed by (id, px, col)
// because widget.Icon caches rasterized ops without internal locking.
func DrawIcon(gtx layout.Context, id IconID, size unit.Dp, col color.NRGBA) layout.Dimensions {
	px := max(gtx.Dp(size), 1)
	if gtx.Constraints.Max.X > 0 {
		px = min(px, gtx.Constraints.Max.X)
	}
	if gtx.Constraints.Max.Y > 0 {
		px = min(px, gtx.Constraints.Max.Y)
	}
	px = max(px, 1)

	key := iconCacheKey{id: id, px: px, col: col}
	iconCacheMu.Lock()
	defer iconCacheMu.Unlock()

	ic, ok := iconCache[key]
	if !ok {
		if len(iconCache) > maxCachedIcons {
			clear(iconCache)
		}
		var err error
		ic, err = widget.NewIcon(iconBytes(id))
		if err != nil {
			return layout.Dimensions{}
		}
		iconCache[key] = ic
	}

	iconGtx := gtx
	iconGtx.Constraints.Min = image.Pt(px, px)
	iconGtx.Constraints.Max = image.Pt(px, px)
	return ic.Layout(iconGtx, col)
}
