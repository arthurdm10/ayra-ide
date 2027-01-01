package panels

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

var simdLaneHeaders = [64]string{
	"[0]", "[1]", "[2]", "[3]", "[4]", "[5]", "[6]", "[7]",
	"[8]", "[9]", "[10]", "[11]", "[12]", "[13]", "[14]", "[15]",
	"[16]", "[17]", "[18]", "[19]", "[20]", "[21]", "[22]", "[23]",
	"[24]", "[25]", "[26]", "[27]", "[28]", "[29]", "[30]", "[31]",
	"[32]", "[33]", "[34]", "[35]", "[36]", "[37]", "[38]", "[39]",
	"[40]", "[41]", "[42]", "[43]", "[44]", "[45]", "[46]", "[47]",
	"[48]", "[49]", "[50]", "[51]", "[52]", "[53]", "[54]", "[55]",
	"[56]", "[57]", "[58]", "[59]", "[60]", "[61]", "[62]", "[63]",
}

type simdColCache struct {
	th       *uitheme.ResolvedTheme
	metric   unit.Metric
	format   debug.SIMDFormat
	regs     []debug.SIMDRegister
	colW     int
	maxLanes int
	gap      int
}

// measureSIMDLanes computes and caches a fixed column width and lane count
// across regs so lane columns line up vertically across vector rows.
func (s *Shell) measureSIMDLanes(gtx layout.Context, regs []debug.SIMDRegister, format debug.SIMDFormat) simdColCache {
	c := &s.simdCols
	if c.th == s.th && c.metric == gtx.Metric && c.format == format && slices.EqualFunc(c.regs, regs, func(a, b debug.SIMDRegister) bool {
		return a.Name == b.Name && a.Width == b.Width && a.Changed == b.Changed && bytes.Equal(a.Bytes, b.Bytes) && bytes.Equal(a.PrevBytes, b.PrevBytes)
	}) {
		return *c
	}

	probe := gtx.Disabled()
	probe.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	measure := func(txt string) int {
		m := op.Record(probe.Ops)
		w := s.th.Label(config.SectionMemory, font.Bold, txt).Layout(probe).Size.X
		m.Stop()
		return w
	}

	colW := measure("00000")
	maxLanes := 0
	for _, r := range regs {
		maxLanes = max(maxLanes, debug.SIMDLaneCount(r.Width, format))
		for _, txt := range debug.DecodeSIMDLanes(r.Bytes, format) {
			colW = max(colW, measure(txt))
		}
		if r.Changed && len(r.PrevBytes) >= len(r.Bytes) {
			for _, txt := range debug.DecodeSIMDLanes(r.PrevBytes, format) {
				colW = max(colW, measure(txt))
			}
		}
	}
	if maxLanes > 0 {
		colW = max(colW, measure(simdLaneHeaders[min(maxLanes-1, len(simdLaneHeaders)-1)]))
	}

	*c = simdColCache{
		th:       s.th,
		metric:   gtx.Metric,
		format:   format,
		regs:     regs,
		colW:     colW + gtx.Dp(unit.Dp(4)),
		maxLanes: maxLanes,
		gap:      gtx.Dp(unit.Dp(6)),
	}
	return *c
}

func (s *Shell) layoutSIMD(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	regs := snap.Debug.SIMD
	canEdit := snap.DebugState == app.DebugStopped && snap.HistoryCursor < 0

	if !canEdit {
		s.simdEditReg = ""
		s.simdEditLane = -1
	}
	if s.simdEditReg != "" {
		for {
			ev, ok := s.simdEditInput.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				reg, lane := s.simdEditReg, s.simdEditLane
				val := strings.TrimSpace(s.simdEditInput.Text())
				s.simdEditReg = ""
				s.simdEditLane = -1
				if val != "" {
					s.ctrl.WriteSIMDLane(reg, lane, val)
				}
				break
			}
		}
	}

	cols := s.measureSIMDLanes(gtx, regs, snap.SIMDFormat)
	padH := gtx.Dp(unit.Dp(8))
	markW := gtx.Dp(unit.Dp(12))
	nameW := gtx.Dp(unit.Dp(52))
	availW := max(gtx.Constraints.Max.X-2*padH-markW-nameW, cols.colW)
	visibleLanes := max((availW+cols.gap)/(cols.colW+cols.gap), 1)
	maxFirst := max(cols.maxLanes-visibleLanes, 0)
	if s.btnSIMDLanesPrev.Clicked(gtx) {
		s.simdFirstLane = max(s.simdFirstLane-visibleLanes, 0)
	}
	if s.btnSIMDLanesNext.Clicked(gtx) {
		s.simdFirstLane = min(s.simdFirstLane+visibleLanes, maxFirst)
	}
	s.simdFirstLane = min(max(s.simdFirstLane, 0), maxFirst)
	paged := cols.maxLanes > visibleLanes
	firstLane := s.simdFirstLane
	endLane := min(firstLane+visibleLanes, cols.maxLanes)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var hdr [6]layout.FlexChild
				h := hdr[:0]
				h = append(h,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, fmt.Sprintf("%d vec regs", len(regs)))
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, flexSpacer),
				)
				if paged {
					prevFg := p.TextMuted
					if firstLane > 0 {
						prevFg = p.Text
					}
					nextFg := p.TextMuted
					if firstLane < maxFirst {
						nextFg = p.Text
					}
					h = append(h,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactIconButton(gtx, s.th, config.SectionRegisters, &s.btnSIMDLanesPrev, components.IconChevronLeft, "Earlier SIMD lanes", prevFg, false)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(3)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactIconButton(gtx, s.th, config.SectionRegisters, &s.btnSIMDLanesNext, components.IconChevronRight, "More SIMD lanes", nextFg, false)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					)
				}
				h = append(h, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, s.th, config.SectionRegisters, &s.btnSIMDFmt, "Lane: "+snap.SIMDFormat.String(), p.Accent, false)
				}))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, h...)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(regs) == 0 || cols.maxLanes == 0 {
				return layout.Dimensions{}
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutSIMDLaneHeader(gtx, cols, firstLane, endLane)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			for len(s.simdLaneBtns) < len(regs) {
				s.simdLaneBtns = append(s.simdLaneBtns, nil)
			}

			// The control rows lead the list so a short panel can scroll past
			// them; with no vector registers one message item follows them.
			fp := snap.Debug.FPControl
			return material.List(s.th.Material, &s.simdList).Layout(gtx, len(fp)+max(len(regs), 1), func(gtx layout.Context, i int) layout.Dimensions {
				if i < len(fp) {
					return s.layoutFPControlRow(gtx, fp[i])
				}
				if len(regs) == 0 {
					return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, "Start Debug to inspect live XMM/YMM/ZMM registers.")
						l.Color = p.TextMuted
						return l.Layout(gtx)
					})
				}
				i -= len(fp)
				r := regs[i]
				lanes := debug.DecodeSIMDLanes(r.Bytes, snap.SIMDFormat)
				for len(s.simdLaneBtns[i]) < len(lanes) {
					s.simdLaneBtns[i] = append(s.simdLaneBtns[i], widget.Clickable{})
				}
				if canEdit {
					for laneIdx := firstLane; laneIdx < min(len(lanes), endLane); laneIdx++ {
						if s.simdLaneBtns[i][laneIdx].Clicked(gtx) {
							s.simdEditReg = r.Name
							s.simdEditLane = laneIdx
							s.simdEditInput.SetText(lanes[laneIdx])
							gtx.Execute(key.FocusCmd{Tag: &s.simdEditInput})
						}
					}
				}

				bg := p.PanelBg
				if snap.ZebraRows && i%2 == 1 {
					bg = p.HeaderBg
				}
				nameWeight := font.Bold
				nameColor := p.Register
				mark := " "
				if r.Changed {
					mark = "*"
					nameColor = p.RegChanged
				}

				var prevLanes []string
				hasPrevSubRow := false
				if r.Changed && len(r.PrevBytes) >= len(r.Bytes) {
					for laneIdx := firstLane; laneIdx < min(len(lanes), endLane); laneIdx++ {
						if debug.SIMDLaneChanged(r, snap.SIMDFormat, laneIdx) {
							hasPrevSubRow = true
							break
						}
					}
					if hasPrevSubRow {
						prevLanes = debug.DecodeSIMDLanes(r.PrevBytes, snap.SIMDFormat)
					}
				}

				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions {
						return fillMinRect(gtx, bg)
					},
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							row := func(gtx layout.Context) layout.Dimensions {
								var childBuf [68]layout.FlexChild
								children := childBuf[:0]
								children = append(children,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = markW
										l := s.th.Label(config.SectionRegisters, font.Bold, mark)
										l.Color = p.RegChanged
										return l.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = nameW
										l := s.th.Label(config.SectionRegisters, nameWeight, r.Name)
										l.Color = nameColor
										return l.Layout(gtx)
									}),
								)
								for laneIdx := firstLane; laneIdx < min(len(lanes), endLane); laneIdx++ {
									if laneIdx > firstLane {
										children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
									}
									text := lanes[laneIdx]
									laneChanged := debug.SIMDLaneChanged(r, snap.SIMDFormat, laneIdx)
									children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if s.simdEditReg == r.Name && s.simdEditLane == laneIdx && canEdit {
											w := max(cols.colW, gtx.Dp(unit.Dp(72)))
											gtx.Constraints.Min.X = w
											gtx.Constraints.Max.X = min(max(w, gtx.Dp(unit.Dp(96))), gtx.Constraints.Max.X)
											return components.TextField(gtx, s.th, config.SectionRegisters, &s.simdEditInput, text)
										}
										valFg := p.Text
										valWeight := font.Normal
										if laneChanged {
											valFg = p.RegChanged
											valWeight = font.Bold
										}
										return s.simdLaneBtns[i][laneIdx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = cols.colW
											gtx.Constraints.Max.X = cols.colW
											l := s.th.Label(config.SectionMemory, valWeight, text)
											l.Color = valFg
											l.MaxLines = 1
											dims := l.Layout(gtx)
											dims.Size.X = cols.colW
											if laneChanged {
												barH := max(gtx.Dp(unit.Dp(2)), 1)
												paint.FillShape(gtx.Ops, p.RegChanged, clip.Rect{
													Min: image.Pt(0, max(dims.Size.Y-barH, 0)),
													Max: dims.Size,
												}.Op())
											}
											return dims
										})
									}))
								}
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
							}
							if !hasPrevSubRow {
								return row(gtx)
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(row),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									var prevBuf [68]layout.FlexChild
									prevChildren := prevBuf[:0]
									prevChildren = append(prevChildren,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = markW + nameW
											l := s.th.Label(config.SectionRegisters, font.Normal, "   ←")
											l.Color = p.TextMuted
											l.MaxLines = 1
											return l.Layout(gtx)
										}),
									)
									for laneIdx := firstLane; laneIdx < min(len(prevLanes), endLane); laneIdx++ {
										if laneIdx > firstLane {
											prevChildren = append(prevChildren, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
										}
										changed := debug.SIMDLaneChanged(r, snap.SIMDFormat, laneIdx)
										prevText := ""
										if changed {
											prevText = prevLanes[laneIdx]
										}
										prevChildren = append(prevChildren, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = cols.colW
											gtx.Constraints.Max.X = cols.colW
											if prevText == "" {
												return layout.Dimensions{Size: image.Pt(cols.colW, 0)}
											}
											l := s.th.Label(config.SectionMemory, font.Normal, prevText)
											l.Color = p.TextMuted
											l.MaxLines = 1
											dims := l.Layout(gtx)
											dims.Size.X = cols.colW
											return dims
										}))
									}
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, prevChildren...)
								}),
							)
						})
					},
				)
			})
		}),
	)
}

func (s *Shell) layoutSIMDLaneHeader(gtx layout.Context, cols simdColCache, firstLane, endLane int) layout.Dimensions {
	p := s.th.Palette
	markW := gtx.Dp(unit.Dp(12))
	nameW := gtx.Dp(unit.Dp(52))
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				var hdrBuf [68]layout.FlexChild
				children := hdrBuf[:0]
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(markW, 0)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = nameW
						l := s.th.Label(config.SectionRegisters, font.Bold, "REG")
						l.Color = p.TextMuted
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
				)
				for laneIdx := firstLane; laneIdx < min(endLane, len(simdLaneHeaders)); laneIdx++ {
					if laneIdx > firstLane {
						children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
					}
					hdr := simdLaneHeaders[laneIdx]
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = cols.colW
						gtx.Constraints.Max.X = cols.colW
						l := s.th.Label(config.SectionMemory, font.Bold, hdr)
						l.Color = p.TextMuted
						l.MaxLines = 1
						dims := l.Layout(gtx)
						dims.Size.X = cols.colW
						return dims
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			})
		},
	)
}

// layoutFPControlRow draws one control register, wrapping the fields so none
// is cut off in a narrow inspector.
func (s *Shell) layoutFPControlRow(gtx layout.Context, r debug.ControlRegister) layout.Dimensions {
	p := s.th.Palette
	cell := func(minWidth unit.Dp, weight font.Weight, text string, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Pt(gtx.Dp(minWidth), 0)
			l := s.th.Label(config.SectionRegisters, weight, text)
			l.Color = fg
			return l.Layout(gtx)
		}
	}
	mark, nameColor := " ", p.Register
	if r.Changed {
		mark, nameColor = "*", p.RegChanged
	}
	cells := []layout.Widget{
		cell(12, font.Bold, mark, p.RegChanged),
		cell(52, font.Bold, r.Name, nameColor),
		cell(0, font.Normal, app.FormatFPControlValue(r)+" ", p.Text),
	}
	for _, f := range r.Fields {
		label := f.Label()
		if label == "" {
			continue
		}
		weight, fg := font.Normal, p.Text
		if f.Changed {
			weight, fg = font.Bold, p.RegChanged
		}
		cells = append(cells, cell(0, weight, label, fg))
	}
	return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return wrapRow(gtx, gtx.Dp(6), cells)
	})
}

// wrapRow places widgets left to right, gap pixels apart, starting a new line
// when the next one does not fit.
func wrapRow(gtx layout.Context, gap int, widgets []layout.Widget) layout.Dimensions {
	var x, y, lineHeight int
	for _, w := range widgets {
		cgtx := gtx
		cgtx.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		dims := w(cgtx)
		call := macro.Stop()
		if x > 0 && x+dims.Size.X > gtx.Constraints.Max.X {
			x, y, lineHeight = 0, y+lineHeight, 0
		}
		offset := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		offset.Pop()
		x += dims.Size.X + gap
		lineHeight = max(lineHeight, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, y+lineHeight)}
}
