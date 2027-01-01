package panels

import (
	"fmt"
	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"image"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type inspectorTab uint8

const (
	inspectorTabStack inspectorTab = iota
	inspectorTabMemory
	inspectorTabSIMD
	inspectorTabWatch
	inspectorTabDisasm
	inspectorTabTrace
	inspectorTabHistory
	inspectorTabVMMap
)

func isOverflowInspectorTab(t inspectorTab) bool {
	return t == inspectorTabTrace || t == inspectorTabHistory || t == inspectorTabVMMap
}

type inspectorTabLabels struct {
	valid        bool
	watchCount   int
	traceCount   int
	histCount    int
	vmmapCount   int
	active       inspectorTab
	watchLabel   string
	moreLabel    string
	traceLabel   string
	historyLabel string
	vmmapLabel   string
}

func (c *inspectorTabLabels) sync(snap app.StateSnapshot, active inspectorTab) {
	wc := len(snap.Values) + len(snap.Watchpoints)
	tc := len(snap.Trace.Rows)
	hc := len(snap.History)
	vc := len(snap.Debug.VMMap)
	if c.valid && c.watchCount == wc && c.traceCount == tc && c.histCount == hc && c.vmmapCount == vc && c.active == active {
		return
	}
	c.valid = true
	c.watchCount, c.traceCount, c.histCount, c.vmmapCount, c.active = wc, tc, hc, vc, active
	if wc > 0 {
		c.watchLabel = fmt.Sprintf("Watch (%d)", wc)
	} else {
		c.watchLabel = "Watch"
	}
	if tc > 0 {
		c.traceLabel = fmt.Sprintf("Trace (%d)", tc)
	} else {
		c.traceLabel = "Trace"
	}
	if hc > 0 {
		c.historyLabel = fmt.Sprintf("History (%d)", hc)
	} else {
		c.historyLabel = "History"
	}
	if vc > 0 {
		c.vmmapLabel = fmt.Sprintf("VMMap (%d)", vc)
	} else {
		c.vmmapLabel = "VMMap"
	}
	switch active {
	case inspectorTabTrace:
		c.moreLabel = c.traceLabel
	case inspectorTabHistory:
		c.moreLabel = c.historyLabel
	case inspectorTabVMMap:
		c.moreLabel = c.vmmapLabel
	default:
		if act := tc + hc; act > 0 {
			c.moreLabel = fmt.Sprintf("More (%d)", act)
		} else {
			c.moreLabel = "More"
		}
	}
}

var (
	placeholderFlagEntries = []debug.FlagEntry{
		{Name: "CF"}, {Name: "PF"}, {Name: "AF"}, {Name: "ZF"},
		{Name: "SF"}, {Name: "DF"}, {Name: "OF"},
	}
	placeholderRegEntries = []debug.RegisterEntry{
		{Name: "RAX"}, {Name: "RBX"}, {Name: "RCX"}, {Name: "RDX"},
		{Name: "RSI"}, {Name: "RDI"}, {Name: "RBP"}, {Name: "RSP"},
		{Name: "R8"}, {Name: "R9"}, {Name: "R10"}, {Name: "R11"},
		{Name: "R12"}, {Name: "R13"}, {Name: "R14"}, {Name: "R15"},
		{Name: "RIP"},
	}
)

func (s *Shell) layoutInspectorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	if s.binaryContextActive(snap) {
		return s.layoutBinaryContextDock(gtx, snap)
	}
	p := s.th.Palette
	dbg := snap.Debug
	s.regSplit.values.update(&dbg)
	// The hint is for a tall column only: it must not cost registers.
	s.idleFlagsHint = snap.DebugState == app.DebugIdle && gtx.Constraints.Max.Y >= gtx.Dp(700)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			m := op.Record(gtx.Ops)
			part := gtx
			part.Constraints.Min.Y = 0
			flagsHeight := s.layoutFlagsSection(part, snap).Size.Y
			flags := m.Stop()
			m = op.Record(gtx.Ops)
			part.Constraints.Max.Y = 1 << 20
			bannersHeight := s.layoutBanners(part, snap).Size.Y
			banners := m.Stop()

			// With room to spare the flags and banners stand above the split.
			// In a short column the banners take from the registers' half only,
			// scrolling if need be. In a shorter one the flags go with them, then
			// the header of the registers.
			line := gtx.Sp(s.th.Section(config.SectionMemory).LineHeight)
			roomy := gtx.Constraints.Max.Y-flagsHeight-bannersHeight >= bannersRoomLines*line
			flagsScroll := !roomy && gtx.Constraints.Max.Y-flagsHeight < flagsRoomLines*line

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					var dims layout.Dimensions
					if !flagsScroll {
						flags.Add(gtx.Ops)
						dims.Size = image.Pt(gtx.Constraints.Max.X, flagsHeight)
					}
					if roomy {
						off := op.Offset(image.Pt(0, dims.Size.Y)).Push(gtx.Ops)
						banners.Add(gtx.Ops)
						off.Pop()
						dims.Size.Y += bannersHeight
					}
					return dims
				}),

				// Resizable Registers (top) / Stack|Memory|Disasm|SIMD|Watch tabs (bottom)
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					s.fitInspectorSplit(gtx, snap, roomy)
					ratio := s.inspectorSplit.Ratio
					defer func() {
						st := &s.regSplit
						// A ratio that Layout changes is one the user dragged.
						if s.inspectorSplit.Ratio != ratio {
							st.dragged = true
							if s.learnLayout.active {
								s.learnLayout.inspDragged = true
							}
						}
						// A click moves the focus after the divider was placed.
						if !roomy && !st.dragged && !st.held && s.lowerHasFocus(gtx) != st.lower {
							gtx.Execute(op.InvalidateCmd{})
						}
					}()
					return s.inspectorSplit.Layout(gtx, s.th,
						func(gtx layout.Context) layout.Dimensions {
							s.regCols.update(gtx)
							tbl := s.registerTable(gtx, snap)
							if roomy {
								// The banners stood here and had the focus.
								if gtx.Focused(&s.regCols.top.tag) {
									s.focusPanel(gtx, panelRegisters)
								}
								s.regCols.top.list.Position = layout.Position{}
								s.regCols.compact = false
								return s.layoutRegisterPanel(gtx, tbl, true)
							}
							if !flagsScroll {
								return s.layoutShortRegisters(gtx, tbl, scrollPart{banners, bannersHeight})
							}
							return s.layoutShortRegisters(gtx, tbl, scrollPart{flags, flagsHeight}, scrollPart{banners, bannersHeight})
						},
						func(gtx layout.Context) layout.Dimensions {
							list := &s.stackList
							switch s.activeInspectorTab {
							case inspectorTabMemory:
								list = &s.memList
							case inspectorTabDisasm:
								list = s.disasmScrollList(snap)
							case inspectorTabSIMD:
								list = &s.simdList
							case inspectorTabWatch:
								list = &s.watchList
							case inspectorTabVMMap:
								list = &s.vmmapList
							case inspectorTabHistory:
								list = &s.historyList
							case inspectorTabTrace:
								list = &s.traceList
							}
							return s.panelFrame(gtx, panelInspector, list, func(gtx layout.Context) layout.Dimensions {
								// The callout strip is already off Max.Y.
								strip := s.calloutHeight(gtx, panelInspector)
								var tabBarH int
								inlineDisasmPlace := s.activeInspectorTab == inspectorTabDisasm && gtx.Constraints.Max.X >= gtx.Dp(400)
								dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										d := s.layoutInspectorTabBar(gtx, snap)
										tabBarH = d.Size.Y
										if h := strip + d.Size.Y + gtx.Dp(1); h != s.regSplit.tabsH {
											s.regSplit.tabsH = h
											gtx.Execute(op.InvalidateCmd{})
										}
										return d
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.HDivider(gtx, p.Border)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if s.activeInspectorTab != inspectorTabDisasm || inlineDisasmPlace {
											return layout.Dimensions{}
										}
										return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnDisasmPlace, "Open in main", p.Text, false)
											})
										})
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										switch s.activeInspectorTab {
										case inspectorTabMemory:
											return s.layoutMemory(gtx, snap)
										case inspectorTabDisasm:
											return s.layoutDisasm(gtx, snap)
										case inspectorTabSIMD:
											return s.layoutSIMD(gtx, snap)
										case inspectorTabWatch:
											return s.layoutWatchTab(gtx, snap)
										case inspectorTabVMMap:
											return s.layoutVMMap(gtx, dbg.VMMap, snap.ZebraRows)
										case inspectorTabHistory:
											return s.layoutHistory(gtx, snap)
										case inspectorTabTrace:
											return s.layoutTrace(gtx, snap)
										default:
											return s.layoutStack(gtx, &dbg, snap)
										}
									}),
								)
								if s.inspectorMoreMenu.IsOpen() {
									menuW := gtx.Sp(s.th.Section(config.SectionStack).Size * 14)
									s.inspectorMoreMenu.MoveTo(image.Pt(max(0, dims.Size.X-menuW), tabBarH))
									s.inspectorMoreMenu.Layout(gtx, s.th, config.SectionStack)
								}
								return dims
							})
						},
					)
				}),
			)
		},
	)
}

// layoutRegisterPanel draws the registers, without their header when that
// scrolls with the banners.
func (s *Shell) layoutRegisterPanel(gtx layout.Context, tbl registerTable, header bool) layout.Dimensions {
	return s.panelFrame(gtx, panelRegisters, &s.regList, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !header {
					return layout.Dimensions{}
				}
				return s.layoutRegistersHeader(gtx, tbl)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return s.layoutRegisters(gtx, tbl)
			}),
		)
	})
}

// regSplit moves the inspector's divider for short columns until the user
// drags it.
type regSplit struct {
	base    float32 // the ratio to return to
	dragged bool
	lower   bool // the lower pane had the focus last, of the two halves
	held    bool // a pointer is down on a panel, so the divider stays put
	strip   panelTag
	stop    liveStopKey // the last stop whose changes the registers have shown
	tabsH   int         // height of the lower pane down to its tabs, from the last frame
	rows    rowHeights
	values  explainedValues
}

// rowHeights remembers measured register row heights, which cost too much to
// measure in every frame. The registers are compared by value: every snapshot
// copies them.
type rowHeights struct {
	regs    []debug.RegisterEntry // those the heights are of
	keys    [4]rowKey             // a frame asks for at most three
	heights [4]int
	next    int
}

// rowKey is what a row height depends on besides the registers. A change of
// theme, font or UI scale resolves a new theme.
type rowKey struct {
	th           *uitheme.ResolvedTheme
	metric       unit.Metric
	nameW, width int
	cols         regColumnFit
	changed      bool
}

// fitInspectorSplit moves the divider in a short column that cannot show a
// register row in the registers' share even with one value column. The registers
// then take what a row needs, down to the tabs of the lower pane, or, while the
// lower pane has the focus, give it all they can. Banners and changed marks do
// not count, so that a step does not move the divider. It waits for a pointer to
// lift, so that nothing moves from under a click.
func (s *Shell) fitInspectorSplit(gtx layout.Context, snap app.StateSnapshot, roomy bool) {
	sp, st := s.inspectorSplit, &s.regSplit
	if st.dragged || st.held {
		return
	}
	if st.base == 0 {
		st.base = sp.Ratio
	}
	sp.Ratio = st.base
	if roomy {
		return
	}
	st.lower = s.lowerHasFocus(gtx)
	total := gtx.Constraints.Max.Y - gtx.Dp(components.SplitBarWidth)
	if st.tabsH == 0 || total <= 0 {
		return
	}
	pane := gtx.Disabled()
	pane.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, int(st.base*float32(total))))
	_, need := s.fitShortRegisters(pane, s.registerTable(pane, snap))
	if top := min(need, total-st.tabsH); top > pane.Constraints.Max.Y {
		sp.Ratio = min(float32(top)/float32(total), sp.MaxRatio)
		if st.lower {
			sp.Ratio = sp.MinRatio
		}
	}
}

// lowerHasFocus reports whether the focus is in the lower half of the
// inspector. With the focus in neither half, the last answer stands. A widget
// added to either half belongs in its list here.
func (s *Shell) lowerHasFocus(gtx layout.Context) bool {
	for _, tag := range [...]event.Tag{
		&s.regFocus, &s.regEditInput, &s.btnRegCopy, &s.regCols.top.tag, &s.btnHistBannerLive,
		&s.btnToggleMinorFlags,
		&s.regCols.btns[0], &s.regCols.btns[1], &s.regCols.btns[2],
	} {
		if gtx.Focused(tag) {
			return false
		}
	}
	if anyFocused(gtx, s.flagBtns[:]) || anyFocused(gtx, s.regValRows) || anyFocused(gtx, s.regEditBtns) {
		return false
	}

	for _, tag := range [...]event.Tag{
		&s.subFocus, &s.btnTabStack, &s.btnTabMemory, &s.btnTabSIMD, &s.btnTabWatch, &s.btnTabDisasm, &s.btnTabMore,
		&s.btnTabsLeft, &s.btnTabsRight, &s.btnDisasmPlace, &s.btnSubCopy,
		&s.memInput, &s.memWriteAddr, &s.memWriteHex, &s.btnMemWrite,
		&s.btnMemRSP, &s.btnMemRBP, &s.btnMemRIP, &s.btnMemRSI, &s.btnMemRDI,
		&s.btnMemG1, &s.btnMemG2, &s.btnMemG4, &s.btnMemG8, &s.btnMemASCII,
		&s.btnSIMDFmt, &s.btnSIMDLanesPrev, &s.btnSIMDLanesNext, &s.simdEditInput,
		&s.watchExprInput, &s.btnWatchAdd, &s.btnWatchW1, &s.btnWatchW2, &s.btnWatchW4, &s.btnWatchW8,
		&s.btnWatchKW, &s.btnWatchKR, &s.btnWatchKA,
		&s.btnHistPrev, &s.btnHistNext, &s.btnHistLive,
		&s.traceCols, &s.traceSkip, &s.traceCond, &s.btnTraceSet, &s.btnTraceClear, &s.btnTraceFormat,
	} {
		if gtx.Focused(tag) {
			return true
		}
	}
	if s.inspectorMoreMenu.Focused(gtx) || s.values.focused(gtx) || anyFocused(gtx, s.stack.clicks) || anyFocused(gtx, s.stack.guards) || anyFocused(gtx, s.watchRemoveBtns) || anyFocused(gtx, s.historyRows) {
		return true
	}
	for _, lanes := range s.simdLaneBtns {
		if anyFocused(gtx, lanes) {
			return true
		}
	}
	// The disassembly's widgets are here unless it stands in the main panel.
	if !s.disasmMain && s.disasmHasFocus(gtx) {
		return true
	}
	return s.regSplit.lower
}

func (s *Shell) disasmHasFocus(gtx layout.Context) bool {
	for _, tag := range [...]event.Tag{
		&s.btnDisasmSyntax, &s.btnOpenBinary, &s.btnDebugBinary, &s.btnContinueList, &s.btnEarlierList,
		&s.btnBinaryBack, &s.btnBinaryFwd, &s.btnCloseBinary, &s.binaryFilter, &s.binaryArgs, &s.gotoInput,
	} {
		if gtx.Focused(tag) {
			return true
		}
	}
	for i := range s.staticRows {
		r := &s.staticRows[i]
		if gtx.Focused(&r.click) || gtx.Focused(&r.follow) || gtx.Focused(&r.bp) || gtx.Focused(&r.run) || gtx.Focused(&r.setPC) {
			return true
		}
	}
	return anyFocused(gtx, s.viewTabs[:]) || anyFocused(gtx, s.disasmRows) || anyFocused(gtx, s.disasmBPRows) ||
		anyFocused(gtx, s.disasmAddrRows) || anyFocused(gtx, s.disasmRunRows) || anyFocused(gtx, s.disasmSetPCRows)
}

func anyFocused(gtx layout.Context, btns []widget.Clickable) bool {
	for i := range btns {
		if gtx.Focused(&btns[i]) {
			return true
		}
	}
	return false
}

// layoutRegStrip draws what scrolls above the registers. A press on it gives the
// registers their room back: with the lower pane focused it is most of what
// shows of their half, and it is outside their panel.
func (s *Shell) layoutRegStrip(gtx layout.Context, parts []scrollPart, limit int) layout.Dimensions {
	st := &s.regSplit
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &st.strip, Kinds: pointer.Press | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			st.held = pe.Kind == pointer.Press
			if st.held && st.lower {
				s.pressedTag = &s.regFocus
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
	dims := s.layoutShortBanners(gtx, parts, limit)
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &st.strip)
	return dims
}

// fitShortRegisters narrows tbl to one value column when a changed row would
// not fit gtx otherwise. It also returns the height such a row needs, with the
// callout strip and one line of what scrolls above the registers.
func (s *Shell) fitShortRegisters(gtx layout.Context, tbl registerTable) (registerTable, int) {
	probe := gtx.Disabled()
	probe.Constraints.Min.Y = 0
	probe.Constraints.Max.Y = 1 << 20
	chrome := s.calloutHeight(probe, panelRegisters) + gtx.Sp(s.th.Section(config.SectionRegisters).LineHeight) + gtx.Dp(4)
	row := s.tallestRowHeight(probe, tbl, true)
	if row > gtx.Constraints.Max.Y-chrome {
		tbl = s.oneColumnTable(probe, tbl)
		row = s.tallestRowHeight(probe, tbl, true)
	}
	return tbl, chrome + row
}

// oneColumnTable gives one value column all the room of the rows, with a name
// column no wider than the names.
func (s *Shell) oneColumnTable(gtx layout.Context, tbl registerTable) registerTable {
	m := op.Record(gtx.Ops)
	name := gtx
	name.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	nameW := s.th.Label(config.SectionRegisters, font.Bold, "RAX").Layout(name).Size.X + gtx.Dp(2)
	m.Stop()
	if nameW < tbl.nameW {
		tbl.valueW += tbl.nameW - nameW
		tbl.nameW = nameW
	}
	if col, ok := s.regCols.one(); ok {
		// Narrower sides keep a 64-bit value and its pencil on one line.
		tbl.valueW += 2*gtx.Dp(regRowPad) - gtx.Dp(regRowPadLeft) - gtx.Dp(regRowPadRight) +
			gtx.Dp(regMarkW) - gtx.Dp(regMarkWCompact)
		tbl.compact = true
		tbl.cols = regColumnFit{hexW: tbl.cols.hexW}
		tbl.cols.w[col] = max(tbl.valueW, 0)
	}
	return tbl
}

// calloutHeight returns the height of the lesson callout strip of panel id.
func (s *Shell) calloutHeight(gtx layout.Context, id panelID) int {
	target, text, ok := tutorialCalloutTarget(s.tutorialPtr)
	if !ok || target != id {
		return 0
	}
	defer op.Record(gtx.Ops).Stop()
	gtx.Constraints.Min.Y = 0
	gtx.Constraints.Max.Y = 1 << 20
	empty := func(layout.Context) layout.Dimensions { return layout.Dimensions{} }
	return s.calloutStrip(text, empty)(gtx).Size.Y
}

// layoutShortRegisters draws parts, one under the other, above the registers,
// and scrolls them so that the tallest register row stays whole. The registers'
// header scrolls with them when it would leave less than a line of them.
func (s *Shell) layoutShortRegisters(gtx layout.Context, tbl registerTable, parts ...scrollPart) layout.Dimensions {
	height := 0
	for _, part := range parts {
		height += part.height
	}
	line := gtx.Sp(s.th.Section(config.SectionRegisters).LineHeight)

	tbl, _ = s.fitShortRegisters(gtx, tbl)
	tbl.short = true
	s.regCols.compact = tbl.compact

	probe := gtx.Disabled()
	probe.Constraints.Min.Y = 0
	probe.Constraints.Max.Y = 1 << 20
	m := op.Record(gtx.Ops)
	header := s.layoutRegistersHeader(probe, tbl).Size.Y
	m.Stop()
	limit := gtx.Constraints.Max.Y - s.calloutHeight(probe, panelRegisters) - s.tallestRowHeight(probe, tbl, false)
	headerScrolls := limit-header < min(line+gtx.Dp(10), height) // a banner line and its padding
	if headerScrolls {
		limit = max(limit, line+gtx.Dp(4)) // the height of a flag
		m = op.Record(gtx.Ops)
		head := gtx
		head.Constraints = layout.Constraints{Min: image.Pt(gtx.Constraints.Min.X, 0), Max: probe.Constraints.Max}
		s.layoutRegistersHeader(head, tbl)
		parts = append(parts, scrollPart{m.Stop(), header})
	} else {
		limit -= header
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutRegStrip(gtx, parts, min(limit, gtx.Constraints.Max.Y))
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return s.layoutRegisterPanel(gtx, tbl, !headerScrolls)
		}),
	)
}

// scrollPart is a recorded part of the area above the registers.
type scrollPart struct {
	call   op.CallOp
	height int
}

// bannerScroll scrolls the banners above the registers when they take more
// than their share of the registers' half of the inspector.
type bannerScroll struct {
	list widget.List
	tag  panelTag
}

// Heights in memory text lines of what the flags and banners leave of the
// inspector column.
const (
	// bannersRoomLines is what the split needs for the banners to stand above
	// it: enough in each half for some registers and memory rows.
	bannersRoomLines = 18
	// flagsRoomLines is the least the split can take with the flags above it.
	flagsRoomLines = 12
	// pinnedRoomRows is the least height of the registers, in their tallest
	// rows, that keeps RIP below them.
	pinnedRoomRows = 5
)

// layoutFlagsSection draws the RFLAGS header and strip.
func (s *Shell) layoutFlagsSection(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	canEdit := snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0
	sub := "CPU Flags"
	if canEdit {
		sub = "Click to toggle"
	}
	divider := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return components.HDivider(gtx, p.Border)
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.PanelHeader(gtx, s.th, config.SectionRegisters, "RFLAGS", sub)
		}),
		divider,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutFlagsStrip(gtx, snap.Debug.Flags, canEdit)
		}),
		divider,
	)
}

// layoutBanners draws the banners of the stop, each followed by a divider.
func (s *Shell) layoutBanners(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	dbg := snap.Debug
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Branch Explainer banner (shown only when stopped on a conditional jump)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.Branch == nil {
				return layout.Dimensions{}
			}
			return s.layoutBranchBanner(gtx, dbg.Branch)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.Branch == nil {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// Call and syscall banner (shown before a call or syscall, and on
		// syscall-entry / syscall-return stops)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case s.regSplit.values.pill != "":
				return s.layoutCallBanner(gtx)
			case dbg.Syscall != nil:
				return s.layoutSyscallBanner(gtx, snap.LastSyscall, dbg.Syscall)
			}
			return layout.Dimensions{}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if s.regSplit.values.pill == "" && dbg.Syscall == nil {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// Crash Explainer banner (shown on fatal signals)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.Crash == nil {
				return layout.Dimensions{}
			}
			return s.layoutCrashBanner(gtx, dbg.Crash)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.Crash == nil {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// Guard banner (a guarded stack slot was written)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.GuardHit == nil {
				return layout.Dimensions{}
			}
			return s.layoutGuardBanner(gtx, *dbg.GuardHit, dbg.Backward)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if dbg.GuardHit == nil {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// ABI banner (System V violations found at this stop)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutABIBanner(gtx, abiBannerViolations(snap))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(abiBannerViolations(snap)) == 0 {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// History banner (shown while a past stop is inspected read-only)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.HistoryCursor < 0 || snap.HistoryCursor >= len(snap.History) {
				return layout.Dimensions{}
			}
			return s.layoutHistoryBanner(gtx, snap)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.HistoryCursor < 0 || snap.HistoryCursor >= len(snap.History) {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),

		// Why-flag-changed banner (shown when the last forward instruction changed flags)
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(dbg.FlagReasons) == 0 {
				if s.idleFlagsHint {
					return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return components.Card(gtx, s.th, p.Bg, p.Border, func(gtx layout.Context) layout.Dimensions {
							gtx = fullWidth(gtx)
							return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.Normal, "Flags update on arithmetic & comparisons. Start Debug to inspect.")
								l.Color = p.TextMuted
								return l.Layout(gtx)
							})
						})
					})
				}
				return layout.Dimensions{}
			}
			return s.layoutFlagReasonsBanner(gtx, dbg.FlagReasons)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(dbg.FlagReasons) == 0 && !s.idleFlagsHint {
				return layout.Dimensions{}
			}
			return components.HDivider(gtx, p.Border)
		}),
	)
}

// layoutShortBanners draws parts, one under the other, and scrolls them when
// they are taller than limit.
func (s *Shell) layoutShortBanners(gtx layout.Context, parts []scrollPart, limit int) layout.Dimensions {
	m := op.Record(gtx.Ops)
	height := 0
	for _, part := range parts {
		off := op.Offset(image.Pt(0, height)).Push(gtx.Ops)
		part.call.Add(gtx.Ops)
		off.Pop()
		height += part.height
	}
	content := m.Stop()

	top := &s.regCols.top
	// While it holds the focus it stays a target, even if a step just removed
	// the banner that made it scroll.
	if height <= limit && !gtx.Focused(&top.tag) {
		top.list.Position = layout.Position{}
		content.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
	}
	return s.layoutBannerScroll(gtx, top, content, height, limit)
}

// layoutBannerScroll shows limit pixels of the height tall content. The region
// takes the keyboard focus, and scrolls with the arrow, page, home and end keys.
func (s *Shell) layoutBannerScroll(gtx layout.Context, top *bannerScroll, content op.CallOp, height, limit int) layout.Dimensions {
	line := gtx.Sp(s.th.Section(config.SectionRegisters).LineHeight)
	filters := []event.Filter{key.FocusFilter{Target: &top.tag}}
	for _, n := range panelScrollKeys {
		filters = append(filters, key.Filter{Focus: &top.tag, Name: n})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		pos := &top.list.Position
		switch ke.Name {
		case key.NameUpArrow:
			pos.Offset -= line
		case key.NameDownArrow:
			pos.Offset += line
		case key.NamePageUp:
			pos.Offset -= max(limit-line, line)
		case key.NamePageDown:
			pos.Offset += max(limit-line, line)
		case key.NameHome:
			pos.Offset = 0
		case key.NameEnd:
			pos.Offset = height
		}
		pos.Offset = max(min(pos.Offset, height-limit), 0)
		gtx.Execute(op.InvalidateCmd{})
	}

	gtx.Constraints.Min.Y = 0
	gtx.Constraints.Max.Y = limit
	area := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, min(height, limit))}.Push(gtx.Ops)
	defer area.Pop()
	// Before the content, so that Tab reaches the region, then its buttons.
	event.Op(gtx.Ops, &top.tag)
	top.list.Axis = layout.Vertical
	list := material.List(s.th.Material, &top.list)
	list.AnchorStrategy = material.Overlay
	dims := list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		content.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
	})
	if gtx.Focused(&top.tag) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), s.th.Palette.FocusRing)
	}
	return dims
}

func (s *Shell) layoutFlagsStrip(gtx layout.Context, flags []debug.FlagEntry, canEdit bool) layout.Dimensions {
	p := s.th.Palette
	if len(flags) == 0 {
		flags = placeholderFlagEntries
	}
	tile := func(i int, f debug.FlagEntry, axis layout.Axis, pad unit.Dp) layout.Widget {
		bit := "0"
		if f.Set {
			bit = "1"
		}
		// One string for both: this runs for every flag in a frame.
		semLabel := "*" + f.Name + "=" + bit
		if !f.Changed {
			semLabel = semLabel[1:]
		}
		name := semLabel[:len(semLabel)-len("=0")]
		return func(gtx layout.Context) layout.Dimensions {
			// Only an outline, so that the flags that are set stand out.
			bg, fg, border := p.PanelBg, p.FlagOffFg, p.FlagOffBg
			if f.Set {
				bg, fg = p.FlagOnBg, p.FlagOnFg
				border = p.Accent
			}
			if f.Changed {
				fg = p.RegChanged
				border = p.RegChanged
			}
			nameCol := p.TextMuted
			if f.Set {
				nameCol = fg
			}
			if f.Changed {
				nameCol = p.RegChanged
			}
			drawCard := func(gtx layout.Context) layout.Dimensions {
				dims := components.Card(gtx, s.th, bg, border, func(gtx layout.Context) layout.Dimensions {
					gtx = fullWidth(gtx)
					return layout.Inset{Top: pad, Bottom: pad, Left: unit.Dp(3), Right: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: axis, Alignment: layout.Middle, Spacing: layout.SpaceAround}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.SemiBold, name)
								l.Alignment = text.Middle
								l.TextSize = max(s.th.Section(config.SectionRegisters).Size*0.85, 9)
								l.LineHeight = l.TextSize * 1.15
								l.Color = nameCol
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.Bold, bit)
								l.Alignment = text.Middle
								l.Color = fg
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
						)
					})
				})
				if canEdit && i < len(s.flagBtns) && gtx.Focused(&s.flagBtns[i]) {
					strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
				}
				defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
				semantic.LabelOp(semLabel).Add(gtx.Ops)
				return dims
			}
			if canEdit && i < len(s.flagBtns) {
				return s.flagBtns[i].Layout(gtx, drawCard)
			}
			return drawCard(gtx)
		}
	}

	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(240)) {
			tileW := max((gtx.Constraints.Max.X-3*gtx.Dp(4))/4, 0) // four in a row
			var buf [12]layout.Widget
			children := buf[:0]
			for i, f := range flags {
				w := tile(i, f, layout.Horizontal, 2)
				children = append(children, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X = tileW
					return w(gtx)
				})
			}
			return components.Flow(gtx, 4, children...)
		}
		var buf [16]layout.FlexChild
		items := buf[:0]
		for i, f := range flags {
			if i > 0 {
				items = append(items, layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout))
			}
			items = append(items, layout.Flexed(1, tile(i, f, layout.Vertical, 4)))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, items...)
	})
}

func (s *Shell) layoutBranchBanner(gtx layout.Context, br *debug.BranchInfo) layout.Dimensions {
	p := s.th.Palette
	verdict := "NOT TAKEN"
	vFg := p.Warning
	if br.Taken {
		verdict = "TAKEN"
		vFg = p.Success
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionRegisters, "BRANCH", p.PanelBg, p.Accent)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						txt := fmt.Sprintf("%s %s  [%s | %s]", br.Mnemonic, br.Target, br.Condition, br.FlagState)
						l := s.th.Label(config.SectionRegisters, font.Normal, txt)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionRegisters, verdict, p.PanelBg, vFg)
					}),
				)
			})
		},
	)
}

func (s *Shell) layoutSyscallBanner(gtx layout.Context, info *app.SyscallInfo, raw *debug.SyscallEvent) layout.Dimensions {
	p := s.th.Palette
	ev := *raw
	var argNames []string
	if info != nil {
		ev = info.SyscallEvent
		argNames = info.ArgNames
	}
	phase := "ENTRY"
	phaseFg := p.Accent
	if ev.Phase == "return" {
		phase = "RETURN"
		phaseFg = p.Success
		if ev.Errno != "" {
			phaseFg = p.Danger
		}
	}
	name := ev.Name
	if name == "" {
		name = fmt.Sprintf("#%d", ev.Number)
	}
	var detail string
	if ev.Phase == "return" {
		if ev.Errno != "" {
			detail = fmt.Sprintf("%s (%d) -> %d (-%s)", name, ev.Number, ev.RetVal, ev.Errno)
		} else {
			detail = fmt.Sprintf("%s (%d) -> %d (0x%x)", name, ev.Number, ev.RetVal, uint64(ev.RetVal))
		}
	} else {
		var parts []string
		for i, an := range argNames {
			if i >= len(ev.Args) {
				break
			}
			parts = append(parts, fmt.Sprintf("%s=0x%x", an, ev.Args[i]))
		}
		if len(parts) > 0 {
			detail = fmt.Sprintf("%s (%d)  %s", name, ev.Number, strings.Join(parts, " "))
		} else {
			detail = fmt.Sprintf("%s (%d)", name, ev.Number)
		}
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionRegisters, "SYS "+phase, p.PanelBg, phaseFg)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, detail)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}

// abiBannerViolations returns the violations the ABI banner shows: none while
// the checker is toggled off.
func abiBannerViolations(snap app.StateSnapshot) []debug.ABIViolation {
	if !snap.ABICheck || len(snap.Debug.ABI.Violations) == 0 {
		return nil
	}
	return snap.Debug.ABI.Violations
}

// abiBannerTitle is the banner headline. The icon beside it and the
// word keep the warning readable without color.
func abiBannerTitle(vs []debug.ABIViolation) string {
	if len(vs) == 1 {
		return "ABI violation"
	}
	return fmt.Sprintf("ABI violations (%d)", len(vs))
}

// layoutABIBanner draws one line per System V ABI violation found at the
// current stop; it draws nothing for an empty list.
func (s *Shell) layoutABIBanner(gtx layout.Context, vs []debug.ABIViolation) layout.Dimensions {
	if len(vs) == 0 {
		return layout.Dimensions{}
	}
	lines := make([]string, len(vs))
	for i, v := range vs {
		lines[i] = v.Message
	}
	return s.layoutWarningBanner(gtx, abiBannerTitle(vs), lines)
}

// guardBanner keeps the text of the guard banner, so that it is not built for each
// frame.
type guardBanner struct {
	of       debug.GuardHit
	backward bool
	title    string
	lines    []string
}

func (s *Shell) layoutGuardBanner(gtx layout.Context, h debug.GuardHit, backward bool) layout.Dimensions {
	b := &s.guardText
	if b.title == "" || b.of != h || b.backward != backward {
		title, detail := app.GuardHitText(h, backward)
		*b = guardBanner{of: h, backward: backward, title: title, lines: []string{detail}}
	}
	return s.layoutWarningBanner(gtx, b.title, b.lines)
}

// layoutWarningBanner draws title in the danger color beside an icon, and lines
// under it.
func (s *Shell) layoutWarningBanner(gtx layout.Context, title string, lines []string) layout.Dimensions {
	p := s.th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.IconLabel(gtx, s.th, config.SectionRegisters, font.Bold, components.IconWarning, title, p.Danger)
					}),
				}
				for _, line := range lines {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, line)
						l.Color = p.Text
						return l.Layout(gtx)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		},
	)
}

// crashLabel names a fatal signal and, when known, the address that faulted.
// A replay may know neither Code nor FaultAddr, and the kernel has no address for
// SI_KERNEL, so 0 there is not a null pointer.
func crashLabel(cr *debug.CrashInfo) string {
	label := cr.Signal
	if cr.CodeName != "" {
		label += " / " + cr.CodeName
	}
	memoryFault := cr.Signal == "SIGSEGV" || cr.Signal == "SIGBUS"
	if cr.FaultAddr != 0 || cr.Code != 0 && cr.CodeName != "SI_KERNEL" && memoryFault {
		label += fmt.Sprintf(" @ 0x%x", cr.FaultAddr)
	}
	return label
}

func (s *Shell) layoutCrashBanner(gtx layout.Context, cr *debug.CrashInfo) layout.Dimensions {
	p := s.th.Palette
	codeLabel := crashLabel(cr)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, s.th, config.SectionRegisters, "CRASH", p.PanelBg, p.Danger)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.Bold, codeLabel)
								l.Color = p.Danger
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, cr.Summary)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
				}
				if cr.Hint != "" {
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, "Hint: "+cr.Hint)
						l.Color = p.Warning
						return l.Layout(gtx)
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		},
	)
}

// The sides of a register row, and of one that shows one value column.
const (
	regRowPad      unit.Dp = 8
	regRowPadLeft  unit.Dp = 4
	regRowPadRight unit.Dp = 2
	// The column of the changed mark, and its width with one value column.
	regMarkW        unit.Dp = 12
	regMarkWCompact unit.Dp = 8
)

// markWidth returns the width of the column of the changed mark.
func (t registerTable) markWidth() unit.Dp {
	if t.compact {
		return regMarkWCompact
	}
	return regMarkW
}

// sides returns the padding left and right of the rows.
func (t registerTable) sides() (left, right unit.Dp) {
	if t.compact {
		return regRowPadLeft, regRowPadRight
	}
	return regRowPad, regRowPad
}

// registerTable is what the register header and rows of a frame are drawn from.
type registerTable struct {
	regs             []debug.RegisterEntry
	nameW, valueW    int
	cols             regColumnFit // of the rows
	head             regColumnFit // of the headings
	compact          bool         // the rows show one value column
	zebra, canEdit   bool
	short            bool        // the column is too short for many rows
	showBinaryToggle bool        // shows the "Binary Context" return toggle in the header
	stop             liveStopKey // the stop on show, zero while the program runs
}

func (s *Shell) registerTable(gtx layout.Context, snap app.StateSnapshot) registerTable {
	tbl := registerTable{
		regs:             snap.Debug.Registers,
		nameW:            gtx.Dp(unit.Dp(float32(s.th.Section(config.SectionRegisters).Size) * 3.6)),
		zebra:            snap.ZebraRows,
		showBinaryToggle: s.binaryContextAvailable(snap) && s.binaryDock.showCPU,
		canEdit:          snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0,
	}
	if snap.DebugState == app.DebugStopped || snap.HistoryCursor >= 0 {
		tbl.stop = liveStopKey{snap.StopSeq, snap.HistoryCursor}
	}
	if len(tbl.regs) == 0 {
		tbl.regs = placeholderRegEntries
	}
	tbl.valueW = gtx.Constraints.Max.X - gtx.Dp(material.List(s.th.Material, &s.regList).Width()) - gtx.Dp(unit.Dp(8+8+12)) - tbl.nameW
	if tbl.canEdit {
		tbl.valueW -= gtx.Sp(s.th.Section(config.SectionRegisters).Size) + gtx.Dp(unit.Dp(6))
	}
	tbl.cols = s.fitRegColumns(gtx, tbl.regs, tbl.valueW)
	tbl.head = tbl.cols
	return tbl
}

// tallestRowHeight returns the height of the tallest register row, wrapped
// lines and previous value included. With changed set, every row counts as one
// that shows a previous value.
func (s *Shell) tallestRowHeight(gtx layout.Context, tbl registerTable, changed bool) int {
	c := &s.regSplit.rows
	if !slices.EqualFunc(c.regs, tbl.regs, func(a, b debug.RegisterEntry) bool {
		return a.Name == b.Name && a.Value == b.Value && a.PrevValue == b.PrevValue && a.Changed == b.Changed
	}) {
		c.regs = append(c.regs[:0], tbl.regs...)
		c.keys = [len(c.keys)]rowKey{}
	}
	key := rowKey{s.th, gtx.Metric, tbl.nameW, tbl.valueW, tbl.cols, changed}
	if i := slices.Index(c.keys[:], key); i >= 0 {
		return c.heights[i]
	}
	i := c.next
	c.next = (i + 1) % len(c.keys)
	c.keys[i], c.heights[i] = key, s.measureRowHeight(gtx, tbl, changed)
	return c.heights[i]
}

func (s *Shell) measureRowHeight(gtx layout.Context, tbl registerTable, changed bool) int {
	tallest := 0
	for _, r := range tbl.regs {
		tallest = max(tallest, s.rowHeight(gtx, tbl, r, changed))
	}
	return tallest
}

// rowHeight returns the height of the row of r. With changed set, it counts as
// one that shows a previous value.
func (s *Shell) rowHeight(gtx layout.Context, tbl registerTable, r debug.RegisterEntry, changed bool) int {
	defer op.Record(gtx.Ops).Stop()
	name := s.th.Label(config.SectionRegisters, font.Bold, r.Name).Layout(gtx).Size.Y
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(tbl.valueW, 0), gtx.Constraints.Max.Y)}
	weight := font.Normal
	if r.Changed {
		weight = font.Bold
	}
	height := max(name, s.layoutRegValue(gtx, tbl.cols, r.Value, weight, s.th.Palette.Text).Size.Y)
	if r.Changed || changed {
		prev := r.Value
		if r.Changed {
			prev = r.PrevValue
		}
		height += s.layoutRegValue(gtx, tbl.cols, prev, font.Normal, s.th.Palette.Text).Size.Y
	}
	return height + 2*gtx.Dp(2)
}

// revealChanged scrolls a short column's registers, once at each stop on show,
// just enough to bring the first changed one into view. It leaves them alone
// when a changed row is already whole there, or the list is in use. RIP changes
// at nearly every step, so it does not count.
func (s *Shell) revealChanged(gtx layout.Context, tbl registerTable) {
	if tbl.stop == (liveStopKey{}) || tbl.stop == s.regSplit.stop {
		return
	}
	s.regSplit.stop = tbl.stop
	moved := func(r debug.RegisterEntry) bool { return r.Changed && r.Name != "RIP" }
	target := slices.IndexFunc(tbl.regs, moved)
	if !tbl.short || target < 0 || s.regListInUse(gtx) {
		return
	}

	view := gtx.Constraints.Max.Y
	probe := gtx.Disabled()
	probe.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, 1<<20)}
	pos := &s.regList.Position
	for i, y := max(pos.First, 0), -pos.Offset; i < len(tbl.regs) && y < view; i++ {
		h := s.rowHeight(probe, tbl, tbl.regs[i], false)
		if moved(tbl.regs[i]) && y >= 0 && y+h <= view {
			return
		}
		y += h
	}
	offset := 0
	if target > pos.First { // below: its bottom at the bottom of the view
		offset = min(s.rowHeight(probe, tbl, tbl.regs[target], false)-view, 0)
	}
	pos.First, pos.Offset, pos.BeforeEnd = target, offset, true
}

// regListInUse reports whether the user is editing a register, has the focus on
// a row, or holds the list.
func (s *Shell) regListInUse(gtx layout.Context) bool {
	pressed := func(c widget.Clickable) bool { return c.Pressed() }
	return s.regEditIdx >= 0 || s.regList.List.Dragging() || s.regList.Scrollbar.Dragging() ||
		anyFocused(gtx, s.regValRows) || anyFocused(gtx, s.regEditBtns) ||
		slices.ContainsFunc(s.regValRows, pressed) || slices.ContainsFunc(s.regEditBtns, pressed)
}

// layoutRegistersHeader draws the title of the registers with inline format
// toggle chips and the Copy action.
func (s *Shell) layoutRegistersHeader(gtx layout.Context, tbl registerTable) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutRegistersTitle(gtx, tbl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, s.th.Palette.Border)
		}),
	)
}

func (s *Shell) layoutRegistersTitle(gtx layout.Context, tbl registerTable) layout.Dimensions {
	p := s.th.Palette
	seg := func(col int) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			shown := !s.regCols.hidden[col]
			if one, ok := s.regCols.one(); ok && tbl.compact {
				shown = col == one
			}
			return components.SegmentedItem(gtx, s.th, config.SectionRegisters, &s.regCols.btns[col], regColumnModes[col].String(), shown, true)
		}
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.Flow(gtx, 6,
							func(gtx layout.Context) layout.Dimensions {
								l := s.th.Label(config.SectionRegisters, font.Bold, "REGISTERS")
								l.Color = p.TextMuted
								l.MaxLines = 1
								return l.Layout(gtx)
							},
							func(gtx layout.Context) layout.Dimensions {
								return components.SegmentedGroup(gtx, s.th, seg(0), seg(1), seg(2))
							},
						)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !tbl.showBinaryToggle {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, s.th, config.SectionRegisters, &s.binaryDock.btnToggleMode, "Binary Context", p.Accent, false)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, s.th, config.SectionRegisters, &s.btnRegCopy, components.IconCopy, "Copy", p.TextMuted, false)
					}),
				)
			})
		},
	)
}

type inspectorTabItem struct {
	btn   *widget.Clickable
	label string
	tab   inspectorTab
}

// tabIndex returns the place of tab t in tabs.
func tabIndex(tabs []inspectorTabItem, t inspectorTab) int {
	return slices.IndexFunc(tabs, func(it inspectorTabItem) bool { return it.tab == t })
}

// inspectorTabsWidth measures the strip with every tab in tabs.
func (s *Shell) inspectorTabsWidth(gtx layout.Context, tabs []inspectorTabItem) int {
	defer op.Record(gtx.Ops).Stop()
	gtx = gtx.Disabled()
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	width := 0
	for _, t := range tabs {
		width += components.StripTab(gtx, s.th, config.SectionStack, t.btn, t.label, s.activeInspectorTab == t.tab).Size.X + gtx.Dp(1)
	}
	return width
}

func (s *Shell) layoutInspectorTabBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	inlineDisasmPlace := s.activeInspectorTab == inspectorTabDisasm && gtx.Constraints.Max.X >= gtx.Dp(400)
	narrow := gtx.Constraints.Max.X < gtx.Dp(220) // no room for both More and a tab
	p := s.th.Palette
	s.inspectorLabels.sync(snap, s.activeInspectorTab)
	lbls := &s.inspectorLabels

	if id, ok := s.inspectorMoreMenu.Update(gtx); ok {
		switch id {
		case "trace":
			s.activeInspectorTab = inspectorTabTrace
		case "history":
			s.activeInspectorTab = inspectorTabHistory
		case "vmmap":
			s.activeInspectorTab = inspectorTabVMMap
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.btnTabMore.Clicked(gtx) {
		if s.inspectorMoreMenu.IsOpen() {
			s.inspectorMoreMenu.Close()
		} else {
			itemLabel := func(t inspectorTab, base string) string {
				if s.activeInspectorTab == t {
					return "* " + base
				}
				return base
			}
			s.inspectorMoreMenu.Show(image.Point{}, []components.MenuItem{
				{ID: "trace", Label: itemLabel(inspectorTabTrace, lbls.traceLabel)},
				{ID: "history", Label: itemLabel(inspectorTabHistory, lbls.historyLabel)},
				{ID: "vmmap", Label: itemLabel(inspectorTabVMMap, lbls.vmmapLabel)},
			})
		}
	}

	all := [...]inspectorTabItem{
		{&s.btnTabStack, "Stack", inspectorTabStack},
		{&s.btnTabMemory, "Memory", inspectorTabMemory},
		{&s.btnTabSIMD, "SIMD", inspectorTabSIMD},
		{&s.btnTabWatch, lbls.watchLabel, inspectorTabWatch},
		{&s.btnTabDisasm, "Disasm", inspectorTabDisasm},
	}
	tabs := all[:]
	if s.disasmMain {
		i := tabIndex(tabs, inspectorTabDisasm)
		tabs = slices.Delete(tabs, i, i+1)
	}
	// The pinned strip scrolls only when it outgrows a narrow or zoomed inspector.
	s.inspectorTabs.Axis = layout.Horizontal
	pos := s.inspectorTabs.Position
	page := max(pos.Count-1, 1) // keeps a tab that was cut
	if s.btnTabsLeft.Clicked(gtx) {
		s.inspectorTabs.ScrollTo(max(pos.First-page, 0))
	}
	if s.btnTabsRight.Clicked(gtx) {
		s.inspectorTabs.ScrollTo(min(pos.First+page, len(tabs)-1))
	}
	arrowsW := 0
	// While any pinned tab is hidden both arrows stay, so the strip has one width and an
	// arrow keeps the focus at the end it scrolls to. There it is only muted.
	arrow := func(btn *widget.Clickable, icon components.IconID, name string, hidden *bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !s.tabsHiddenLeft && !s.tabsHiddenRight {
				return layout.Dimensions{}
			}
			fg := p.TextMuted
			if *hidden {
				fg = p.Text
			}
			dims := components.CompactIconButton(gtx, s.th, config.SectionStack, btn, icon, name, fg, false)
			arrowsW = 2 * dims.Size.X
			return dims
		})
	}
	overflowActive := isOverflowInspectorTab(s.activeInspectorTab)
	moreAccent := p.Text
	if overflowActive || lbls.traceCount+lbls.histCount > 0 {
		moreAccent = p.Accent
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					arrow(&s.btnTabsLeft, components.IconChevronLeft, "Earlier tabs", &s.tabsHiddenLeft),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						dims := s.inspectorTabs.Layout(gtx, len(tabs), func(gtx layout.Context, i int) layout.Dimensions {
							t := tabs[i]
							return layout.Inset{Right: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.StripTab(gtx, s.th, config.SectionStack, t.btn, t.label, s.activeInspectorTab == t.tab)
							})
						})
						if width := gtx.Constraints.Max.X; s.activeInspectorTab != s.tabsShown || width != s.tabsWidth {
							s.tabsShown, s.tabsWidth = s.activeInspectorTab, width
							i := tabIndex(tabs, s.activeInspectorTab)
							if i >= 0 {
								pos := s.inspectorTabs.Position
								last := pos.First + pos.Count - 1
								if i < pos.First || i > last || (i == pos.First && pos.Offset > 0) || (i == last && pos.OffsetLast < 0) {
									s.inspectorTabs.ScrollTo(i)
									gtx.Execute(op.InvalidateCmd{})
								}
							}
						}
						pos := s.inspectorTabs.Position
						left := pos.First > 0 || pos.Offset > 0
						right := pos.First+pos.Count < len(tabs) || pos.OffsetLast < 0
						// The arrows take room themselves: without them all may fit.
						if s.tabsHiddenLeft || s.tabsHiddenRight {
							if total := s.inspectorTabsWidth(gtx, tabs); total <= gtx.Constraints.Max.X+arrowsW {
								left, right = false, false
								s.inspectorTabs.ScrollTo(0)
							}
						}
						if left != s.tabsHiddenLeft || right != s.tabsHiddenRight {
							s.tabsHiddenLeft, s.tabsHiddenRight = left, right
							gtx.Execute(op.InvalidateCmd{})
						}
						return dims
					}),
					arrow(&s.btnTabsRight, components.IconChevronRight, "More tabs", &s.tabsHiddenRight),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(2), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if narrow && !overflowActive {
								return components.CompactIconButton(gtx, s.th, config.SectionStack, &s.btnTabMore, components.IconTreeExpanded, lbls.moreLabel, moreAccent, false)
							}
							return components.CompactMenuButton(gtx, s.th, config.SectionStack, &s.btnTabMore, lbls.moreLabel, moreAccent, overflowActive)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !inlineDisasmPlace {
							return layout.Dimensions{}
						}
						return layout.Inset{Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, s.th, config.SectionStack, &s.btnDisasmPlace, "Open in main", p.Text, false)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, s.th, config.SectionStack, &s.btnSubCopy, components.IconCopy, "Copy", p.TextMuted, false)
					}),
				)
			})
		},
	)
}

func (s *Shell) layoutRegisters(gtx layout.Context, tbl registerTable) layout.Dimensions {
	regs, canEdit := tbl.regs, tbl.canEdit
	for len(s.regValRows) < len(regs) {
		s.regValRows = append(s.regValRows, widget.Clickable{})
	}
	for len(s.regEditBtns) < len(regs) {
		s.regEditBtns = append(s.regEditBtns, widget.Clickable{})
	}

	// Before the field closes, so that an open one holds the list still.
	s.revealChanged(gtx, tbl)

	if !canEdit {
		s.regEditIdx = -1
		s.regEditName = ""
	}
	if s.regEditIdx >= 0 {
		for {
			ev, ok := s.regEditInput.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				raw := s.regEditInput.Text()
				name := s.regEditName
				s.regEditIdx = -1
				s.regEditName = ""
				if val, err := app.ParseUintValue(raw); err != nil {
					s.ctrl.AppendLog("[debug] edit " + name + ": " + err.Error())
				} else {
					s.ctrl.WriteRegister(name, val)
				}
				break
			}
		}
	}

	return s.layoutRegisterRows(gtx, tbl)
}

func (s *Shell) layoutRegisterRows(gtx layout.Context, tbl registerTable) layout.Dimensions {
	p := s.th.Palette
	regs, cols, regNameMinW, zebra, canEdit := tbl.regs, tbl.cols, tbl.nameW, tbl.zebra, tbl.canEdit
	padLeft, padRight := tbl.sides()
	list := material.List(s.th.Material, &s.regList)
	// RIP stays below the list while that scrolls, where there is room for both.
	last := len(regs) - 1
	pinned := false
	if !tbl.short && regs[last].Name == "RIP" {
		probe := gtx.Disabled()
		probe.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, 1<<20)}
		pinned = gtx.Constraints.Max.Y >= pinnedRoomRows*s.tallestRowHeight(probe, tbl, false)
	}
	rowAt := func(gtx layout.Context, i int) layout.Dimensions {
		r := regs[i]
		valColor := p.Text
		valWeight := font.Normal
		if r.Changed {
			valColor = p.RegChanged
			valWeight = font.Bold
		}

		bg := p.PanelBg
		if zebra && i%2 == 1 {
			bg = p.HeaderBg
		}

		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				return fillMinRect(gtx, bg)
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: padLeft, Right: padRight}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					row := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
						// Non-color change cue
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							mark := " "
							if r.Changed {
								mark = "*"
							}
							gtx.Constraints.Min.X = gtx.Dp(tbl.markWidth())
							l := s.th.Label(config.SectionRegisters, font.Bold, mark)
							l.Color = p.RegChanged
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = min(regNameMinW, gtx.Constraints.Max.X)
							l := s.th.Label(config.SectionRegisters, font.Bold, r.Name)
							l.Color = p.Register
							return l.Layout(gtx)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if s.regEditIdx == i && canEdit {
								return components.TextField(gtx, s.th, config.SectionRegisters, &s.regEditInput, "0x... or dec")
							}
							return s.regValRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return s.layoutRegPreview(gtx, tbl, i, s.layoutRegValue(gtx, cols, r.Value, valWeight, valColor))
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !canEdit || !debug.IsWritableRegister(r.Name) || s.regEditIdx == i {
								return layout.Dimensions{}
							}
							btn := &s.regEditBtns[i]
							rowHovered := s.regValRows[i].Hovered() || btn.Hovered()
							rowFocused := gtx.Focused(&s.regValRows[i]) || gtx.Focused(btn)
							showCue := rowHovered || rowFocused
							btnFocused := gtx.Focused(btn)
							return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									sz := s.th.Section(config.SectionRegisters).Size
									if !showCue {
										px := max(gtx.Sp(sz), 1)
										px = max(min(px, min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)), 1)
										dims := layout.Dimensions{Size: image.Pt(px, px)}
										defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
										semantic.LabelOp("Edit " + r.Name).Add(gtx.Ops)
										return dims
									}
									col := p.TextMuted
									if btn.Hovered() || btnFocused {
										col = p.Accent
									}
									dims := components.Mark(gtx, components.IconEdit, sz, col, "Edit "+r.Name)
									if btnFocused {
										strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
									}
									return dims
								})
							})
						}),
					)
					value := row
					if r.Changed && (!pinned || i != last) { // RIP changes at every step
						row = layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(layout.Context) layout.Dimensions { return value }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = min(gtx.Dp(tbl.markWidth())+regNameMinW, gtx.Constraints.Max.X)
										l := s.th.Label(config.SectionRegisters, font.Normal, "   ←")
										l.Color = p.TextMuted
										l.MaxLines = 1
										return l.Layout(gtx)
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return s.layoutRegValue(gtx, cols, r.PrevValue, font.Normal, p.TextMuted)
									}),
								)
							}),
						)
					}
					s.layoutRegCard(gtx, i, row.Size)
					return row
				})
			},
		)
	}
	if !pinned {
		return list.Layout(gtx, len(regs), rowAt)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0 // RIP follows the last row when all fit
			return list.Layout(gtx, last, rowAt)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(list.Width()), 0)
			gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
			return rowAt(gtx, last)
		}),
	)
}
