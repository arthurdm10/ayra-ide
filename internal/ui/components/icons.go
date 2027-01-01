package components

import (
	"image"
	"image/color"
	"sync"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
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
	IconCheck
	IconWarning
	IconEdit
	IconShown
	IconHidden
	IconNewFile
	IconCode
	IconBinary
	IconLearn
	IconSettings
	IconFolderOpen
	IconFileOpen
	IconStepInto
	IconStepOver
	IconStepOut
	IconRecord
	IconCopy
	IconInspector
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
	case IconCheck:
		return icons.NavigationCheck
	case IconWarning:
		return icons.AlertWarning
	case IconEdit:
		return icons.ImageEdit
	case IconShown:
		return icons.ActionVisibility
	case IconHidden:
		return icons.ActionVisibilityOff
	case IconNewFile:
		return icons.ActionNoteAdd
	case IconCode:
		return icons.ActionCode
	case IconBinary:
		return icons.HardwareMemory
	case IconLearn:
		return icons.SocialSchool
	case IconSettings:
		return icons.ActionSettings
	case IconFolderOpen:
		return icons.FileFolderOpen
	case IconFileOpen:
		return icons.EditorInsertDriveFile
	case IconStepInto:
		return icons.NavigationArrowDownward
	case IconStepOver:
		return icons.NavigationSubdirectoryArrowRight
	case IconStepOut:
		return icons.NavigationArrowUpward
	case IconRecord:
		return icons.AVFiberManualRecord
	case IconCopy:
		return icons.ContentContentCopy
	case IconInspector:
		return icons.ActionViewColumn
	default:
		return icons.NavigationClose
	}
}

func sectionIconSize(th *uitheme.ResolvedTheme, sec config.FontSection) unit.Sp {
	return th.Section(sec).LineHeight
}

// DrawIcon renders the vector icon id at size tinted with col. Access to the
// underlying widget.Icon instances is synchronized and keyed by (id, px, col)
// because widget.Icon caches rasterized ops without internal locking.
func DrawIcon(gtx layout.Context, id IconID, size unit.Sp, col color.NRGBA) layout.Dimensions {
	if gtx.Constraints.Max.X <= 0 || gtx.Constraints.Max.Y <= 0 {
		return layout.Dimensions{}
	}
	px := max(gtx.Sp(size), 1)
	px = max(min(px, min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)), 1)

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

// Mark draws an icon that carries meaning without any text beside it, under
// name for screen readers.
func Mark(gtx layout.Context, id IconID, size unit.Sp, col color.NRGBA, name string) layout.Dimensions {
	dims := DrawIcon(gtx, id, size, col)
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	semantic.LabelOp(name).Add(gtx.Ops)
	return dims
}

// IconLabel draws txt after an icon as tall as the text's first line.
func IconLabel(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, weight font.Weight, id IconID, txt string, col color.NRGBA) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return DrawIcon(gtx, id, sectionIconSize(th, sec), col)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := th.Label(sec, weight, txt)
			l.Color = col
			return l.Layout(gtx)
		}),
	)
}
