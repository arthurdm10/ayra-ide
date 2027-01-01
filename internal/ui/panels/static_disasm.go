package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// staticRow holds the widgets of one visible instruction of the static
// listing. Rows share a fixed pool, so their number does not grow with the file.
type staticRow struct {
	index  int              // instruction this slot belongs to; -1 = free
	click  widget.Clickable // select
	follow widget.Clickable // go to Target or Ref
	item   int              // what a result row shows, when index is its position
	bp     widget.Clickable // toggle the breakpoint of an opened binary
	run    widget.Clickable // run to here, while its session is paused
	setPC  widget.Clickable // move the program counter here, likewise
}

// staticMarks is what a row of the static listing shows about debugging.
type staticMarks struct {
	gutter  bool // an opened binary: the breakpoint column
	session bool // its debug session: the column of the current instruction
	bp      bool // a breakpoint is set here
	aligned bool // the listing begins at a known instruction, so one can be set
	rip     bool // this is the current instruction
	colored bool // the instruction is drawn in the syntax colors
	actions bool // the session is paused inside the file: run to and set PC
}

// staticRowPool must exceed the rows any window can show at once.
const staticRowPool = 512

// staticRowFor returns the slot of instruction i, reset when it changes owner
// so that nothing left of the previous row is taken for a click on this one.
func (s *Shell) staticRowFor(i int) *staticRow { return pooledRow(&s.staticRows, i) }

func pooledRow(pool *[]staticRow, i int) *staticRow {
	if *pool == nil {
		*pool = make([]staticRow, staticRowPool)
		for j := range *pool {
			(*pool)[j].index = -1
		}
	}
	r := &(*pool)[i%staticRowPool]
	if r.index != i {
		*r = staticRow{index: i}
	}
	return r
}

// staticDisasmShown reports whether the Disassembly tab shows the static listing
// rather than the live window of a debug session. A session of the opened binary
// keeps the listing for as long as it can show where the program is.
func staticDisasmShown(snap app.StateSnapshot) bool {
	a := &snap.Analysis
	if snap.BinaryDebug {
		return a.Listing != nil && !outsideBinary(snap)
	}
	return snap.DebugState == app.DebugIdle && (a.Listing != nil || a.Err != "" || a.Busy)
}

// outsideBinary reports a binary session whose current instruction is not in the
// listing: a library, the loader, or a file that changed since the launch.
func outsideBinary(snap app.StateSnapshot) bool {
	return snap.BinaryDebug && !snap.BinaryPCInside && snap.Debug.RIP != 0
}

// syncStaticListing starts over for another file, and drops the rows of a
// listing that has been replaced.
func (s *Shell) syncStaticListing(a app.Analysis) {
	file := a.Name
	if a.Opened {
		file = a.Path // a build's path is a new private copy every time
	}
	if file != s.staticFile {
		s.staticList.ScrollTo(0)
		s.gotoErr = ""
	}
	if file != s.staticFile || a.Seq != s.staticSeq {
		s.staticShownRows = s.staticShownRows[:0]
	}
	newListing := a.Seq != s.staticSeq
	s.staticFile, s.staticSeq = file, a.Seq

	if a.NavSeq != s.staticNavSeq {
		s.staticNavSeq = a.NavSeq
		s.gotoErr = ""                 // it is about where the view no longer is
		if s.binaryView != viewGraph { // the graph follows the selection itself
			s.binaryView = viewListing // where a navigation is seen
		}
		pos := s.staticList.Position
		if a.Selected >= 0 && (newListing || a.Selected <= pos.First || a.Selected >= pos.First+pos.Count-1) {
			s.scrollStaticTo(a.Selected)
		}
	}
}

// staticKeys moves the selection with Up and Down, and follows it with Enter,
// while the panel itself holds focus. It runs before the panel's scroll keys,
// so the arrows do not also scroll.
func (s *Shell) staticKeys(gtx layout.Context, a app.Analysis) {
	sel, pos := a.Selected, s.staticList.Position
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &s.mainFocus, Name: key.NameUpArrow},
			key.Filter{Focus: &s.mainFocus, Name: key.NameDownArrow},
			key.Filter{Focus: &s.mainFocus, Name: key.NameReturn},
			key.Filter{Focus: &s.mainFocus, Name: key.NameEnter},
		)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press || a.Listing == nil || len(a.Listing.Insns) == 0 {
			continue
		}
		switch ke.Name {
		case key.NameReturn, key.NameEnter:
			if sel >= 0 {
				s.ctrl.FollowInsn(sel)
			}
		default:
			switch {
			case sel < 0:
				sel = pos.First
			case ke.Name == key.NameUpArrow:
				sel--
			default:
				sel++
			}
			sel = max(0, min(sel, len(a.Listing.Insns)-1))
			s.ctrl.SelectInsn(sel)
			scrollToSelection(&s.staticList, pos, sel)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
}

// layoutStaticDisasm draws the listing of the analyzed binary: a header, the
// load state, and the virtualized instructions.
func (s *Shell) layoutStaticDisasm(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	a := snap.Analysis
	s.staticList.Axis = layout.Vertical
	s.syncStaticListing(a)
	s.updateViewTabs(gtx, a)
	view := s.shownView(a)
	wideHeader := a.Listing != nil && gtx.Constraints.Max.X >= gtx.Dp(680)
	inlineGraph := view == viewGraph && a.Listing != nil && gtx.Constraints.Max.X >= gtx.Dp(560)
	if view == viewGraph {
		s.updateCFGButtons(gtx, a)
	}
	// Built even when another view is shown: it keeps the row clicks current.
	var body layout.Widget
	switch {
	case view == viewGraph:
		body = func(gtx layout.Context) layout.Dimensions { return s.layoutCFG(gtx, a, !inlineGraph) }
	case view != viewListing:
		body = s.binaryViewBody(gtx, a, view)
	}

	// Clicks are read before the list moves a slot to another row.
	for _, i := range s.staticShownRows {
		r := s.staticRowFor(i)
		if r.click.Clicked(gtx) {
			s.ctrl.SelectInsn(i)
			gtx.Execute(key.FocusCmd{Tag: &s.mainFocus}) // for the arrows and Enter
			gtx.Execute(op.InvalidateCmd{})
		}
		// The buttons lie on the row, so their clicks are also row clicks.
		if r.follow.Clicked(gtx) {
			s.ctrl.FollowInsn(i)
			gtx.Execute(op.InvalidateCmd{})
		}
		if a.Listing == nil || i >= len(a.Listing.Insns) {
			continue
		}
		addr := a.Listing.Insns[i].Addr
		if r.bp.Clicked(gtx) {
			s.ctrl.ToggleBinaryBreakpoint(addr)
			gtx.Execute(op.InvalidateCmd{})
		}
		if r.run.Clicked(gtx) {
			s.ctrl.RunToAddress(addr + snap.BinaryLoadBias)
		}
		if r.setPC.Clicked(gtx) {
			s.ctrl.SetNextInstruction(addr + snap.BinaryLoadBias)
		}
	}
	s.staticShownRows = s.staticShownRows[:0]
	if a.Opened {
		s.updateBinaryArgs(gtx, a.Path, snap.BinaryArgs) // first: the click may start with them
	}
	if s.btnDebugBinary.Clicked(gtx) {
		s.ctrl.DebugBinary(false)
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.btnContinueList.Clicked(gtx) {
		s.ctrl.ContinueListing()
	}
	if s.btnEarlierList.Clicked(gtx) {
		s.ctrl.ListEarlier()
	}
	if view == viewListing {
		s.staticKeys(gtx, a)
	}

	var insns []toolchain.Insn
	rows := 0
	info := ""
	if d := a.Listing; d != nil {
		insns, rows = d.Insns, len(d.Insns)
		info = fmt.Sprintf("%d instructions", len(insns))
		if a.Partial {
			info += " · partial"
		}
		if d.Truncated {
			if len(insns) > 0 {
				rows++ // the Continue row
			}
		}
		if !d.Anchored {
			info += " · unverified alignment"
		}
	}

	message := func(txt string, danger bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if txt == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionEditor, font.Normal, txt)
				l.Color = p.TextMuted
				if danger {
					l.Color = p.Danger
				}
				return l.Layout(gtx)
			})
		})
	}
	loading := ""
	if a.Busy {
		loading = "Loading…"
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutStaticHeader(gtx, a, info, wideHeader)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutBinaryRun(gtx, a, snap.DebugState == app.DebugIdle && !snap.Busy)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if wideHeader {
				return layout.Dimensions{}
			}
			return s.layoutViewTabs(gtx, a)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.layoutStaticNav(gtx, a, inlineGraph)
		}),
		message(loading, false),
		message(a.Err, true),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if view != viewListing || !a.Earlier {
				return layout.Dimensions{}
			}
			return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnEarlierList, "Show earlier code…", p.Accent, false)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.HDivider(gtx, p.Border)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if body != nil {
				return body(gtx)
			}
			defer func() {
				// In a short pane the rows above push the selection out.
				if s.staticFollow && a.Selected >= 0 {
					if pos := s.staticList.Position; a.Selected >= pos.First+pos.Count {
						scrollToSelection(&s.staticList, pos, a.Selected)
						gtx.Execute(op.InvalidateCmd{})
					}
				}
				s.staticFollow = false
			}()
			return material.List(s.th.Material, &s.staticList).Layout(gtx, rows, func(gtx layout.Context, i int) layout.Dimensions {
				if i == len(insns) {
					last := insns[i-1]
					return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						label := fmt.Sprintf("Continue from 0x%x…", last.Addr+uint64(last.Size))
						return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnContinueList, label, p.Accent, false)
					})
				}
				text := ""
				if in := &insns[i]; in.HasRef && a.Info != nil {
					if str, ok := a.Info.StringAt(in.Ref); ok {
						// The cut must not leave half a character.
						text = `; "` + strings.ToValidUTF8(str[:min(len(str), 32)], "") + `"`
					}
				}
				m := staticMarks{gutter: a.Opened, session: snap.BinaryDebug, aligned: a.Listing.Anchored}
				_, m.bp = slices.BinarySearch(snap.BinaryBreakpoints, insns[i].Addr)
				if snap.BinaryDebug && snap.DebugState == app.DebugStopped && snap.BinaryPCInside {
					m.actions, m.rip = true, insns[i].Addr == snap.BinaryPC
				}
				m.colored = insnColored(a.Info, m.rip)
				return s.layoutStaticRow(gtx, snap.ZebraRows, i, i == a.Selected, &insns[i], text, m)
			})
		}),
	)
}

// layoutStaticNav draws the go-to field, its error, the history buttons, and
// (on wide panes in Graph view) the inline zoom/fit/callers controls.
func (s *Shell) layoutStaticNav(gtx layout.Context, a app.Analysis, inlineGraph bool) layout.Dimensions {
	for {
		ev, ok := s.gotoInput.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			s.gotoErr = ""
			if err := s.ctrl.GotoBinary(s.gotoInput.Text()); err != nil {
				s.gotoErr = err.Error()
			} else {
				gtx.Execute(key.FocusCmd{Tag: &s.mainFocus})
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if a.Listing == nil {
		return layout.Dimensions{}
	}
	p := s.th.Palette
	button := func(show bool, btn *widget.Clickable, label string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !show {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.CompactButton(gtx, s.th, config.SectionEditor, btn, label, p.Text, false)
			})
		})
	}
	return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return components.TextField(gtx, s.th, config.SectionEditor, &s.gotoInput, s.keyLabel("Symbol or address", app.CmdBinaryGoto))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if s.gotoErr == "" {
					return layout.Dimensions{}
				}
				gtx.Constraints.Max.X /= 2
				return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := s.th.Label(config.SectionEditor, font.Normal, s.gotoErr)
					l.Color = p.Danger
					return l.Layout(gtx)
				})
			}),
			button(a.CanBack, &s.btnBinaryBack, "Back"),
			button(a.CanForward, &s.btnBinaryFwd, "Forward"),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !inlineGraph {
					return layout.Dimensions{}
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							dg := gtx
							dg.Constraints.Max.Y = gtx.Dp(18)
							return components.VDivider(dg, p.Border)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.layoutCFGControls(gtx, a, true)
					}),
				)
			}),
		)
	})
}

// updateBinaryArgs shows stored, the arguments of the file at path, in their
// field and stores what is typed there. Enter does nothing: it must not run a
// program by accident.
func (s *Shell) updateBinaryArgs(gtx layout.Context, path, stored string) {
	ed := &s.binaryArgs
	ed.SingleLine, ed.Submit = true, true // without Submit, Enter types a space
	if ed.Text() != stored {
		ed.SetText(stored) // another file is listed
	}
	for {
		ev, ok := ed.Update(gtx)
		if !ok {
			return
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			s.ctrl.SetBinaryArgs(path, ed.Text())
		}
	}
}

// layoutBinaryRun draws the program arguments of an opened binary and Debug
// Binary, on a row of their own so that both fit a narrow pane. idle enables the
// button: nothing else may be running. The arguments can always be edited, for
// the next start.
func (s *Shell) layoutBinaryRun(gtx layout.Context, a app.Analysis, idle bool) layout.Dimensions {
	if !a.Opened || a.Info == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return components.TextField(gtx, s.th, config.SectionEditor, &s.binaryArgs, "Program arguments")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				color := s.th.Palette.Accent
				if !idle {
					gtx, color = gtx.Disabled(), s.th.Palette.TextMuted
				}
				return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnDebugBinary, "Debug Binary", color, false)
				})
			}),
		)
	})
}

// layoutStaticHeader draws the file's name, metadata, actions, and (on wide
// panes) the view tabs inline on one row.
func (s *Shell) layoutStaticHeader(gtx layout.Context, a app.Analysis, info string, inlineViews bool) layout.Dimensions {
	p := s.th.Palette
	text := func(weight font.Weight, txt string, muted bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, weight, txt)
			l.MaxLines = 1
			if muted {
				l.Color = p.TextMuted
			}
			return l.Layout(gtx)
		}
	}
	flavorBtn := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		if a.Listing == nil {
			return layout.Dimensions{}
		}
		label := "Flavor: AT&T"
		if a.Listing.Syntax == "intel" {
			label = "Flavor: Intel"
		}
		return components.CompactButton(gtx, s.th, config.SectionEditor, &s.btnDisasmSyntax, label, p.Accent, false)
	})
	openCloseBtn := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if !a.Opened {
				return s.layoutOpenBinaryButton(gtx)
			}
			return components.CompactIconButton(gtx, s.th, config.SectionEditor, &s.btnCloseBinary, components.IconClose, "Close binary", p.TextMuted, false)
		})
	})
	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if inlineViews {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X /= 4 // a long name leaves room for the tabs and buttons
					return text(font.Bold, a.Name, false)(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if info == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(8)}.Layout(gtx, text(font.Normal, info, true))
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.layoutViewTabsInline(gtx, a)
					})
				}),
				flavorBtn,
				openCloseBtn,
			)
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(text(font.Bold, a.Name, false)),
					layout.Rigid(text(font.Normal, info, true)),
				)
			}),
			flavorBtn,
			openCloseBtn,
		)
	})
}

// layoutStaticRow draws instruction i, under its label when it has one, as one
// list item so that list indexes stay instruction indexes.
// str is the string the instruction refers to, already formatted, or "".
func (s *Shell) layoutStaticRow(gtx layout.Context, zebra bool, i int, selected bool, in *toolchain.Insn, str string, m staticMarks) layout.Dimensions {
	p := s.th.Palette
	s.staticShownRows = append(s.staticShownRows, i)
	r := s.staticRowFor(i)

	bg, addrColor, sideColor := p.PanelBg, p.LineNum, p.TextMuted
	if zebra && i%2 == 1 {
		bg = p.HeaderBg
	}
	marker, weight := " ", font.Normal
	if selected {
		// Of the colors here, only Text and the syntax colors are contrast-checked
		// on ActiveLineBg for every theme.
		bg, addrColor, sideColor = config.ThinTint(p.ActiveLineBg, p.PanelBg), p.Text, p.Text
		marker, weight = "›", font.Bold
	}
	if m.rip {
		bg, addrColor, sideColor = config.ThinTint(p.ActiveRIPBg, p.PanelBg), p.Text, p.Text
		weight = font.Bold
	}
	// The string first: it is what a narrow column should keep.
	symbol := strings.TrimSpace(str + " " + in.SymbolNote())

	cell := func(weight font.Weight, txt string, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, weight, txt)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		}
	}

	insn := func(gtx layout.Context) layout.Dimensions {
		l := s.th.Label(config.SectionEditor, weight, in.Text)
		l.MaxLines = 1
		if !m.colored {
			return l.Layout(gtx)
		}
		return layoutTokens(gtx, &s.th.Palette, l, s.insnTokens(in.Text))
	}
	side := func(gtx layout.Context) layout.Dimensions {
		l := s.th.Label(config.SectionEditor, font.Normal, symbol)
		l.Color, l.MaxLines = sideColor, 1
		if !m.colored || symbol == "" {
			return l.Layout(gtx)
		}
		// Not scanned: the string can hold quotes and "<".
		end := utf8.RuneCountInString(str)
		tokens := [2]lang.Token{{End: end, Kind: lang.TokenString}, {Start: end, End: utf8.RuneCountInString(symbol), Kind: lang.TokenLabel}}
		return layoutTokens(gtx, &s.th.Palette, l, tokens[:])
	}

	button := func(btn *widget.Clickable, width unit.Dp, name, txt string, fg color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.rowButton(gtx, btn, width, name, cell(font.Bold, txt, fg))
		})
	}
	column := func(show bool, child layout.FlexChild) layout.FlexChild {
		if !show {
			return layout.Rigid(func(layout.Context) layout.Dimensions { return layout.Dimensions{} })
		}
		return child
	}
	mark := app.NoBreakpoint
	if m.bp {
		mark = app.PlainBreakpoint
	}

	dims := r.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx = fullWidth(gtx)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if in.Label == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(6)}.Layout(gtx, cell(font.Bold, in.Label+":", p.Label))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, bg) },
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								column(m.gutter, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.breakpointCell(gtx, &r.bp, mark, m.aligned && (selected || r.bp.Hovered()))
								})),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(unit.Dp(14))
									return cell(font.Bold, marker, p.Text)(gtx)
								}),
								column(m.session, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return s.rowMark(gtx, m.rip, p.Warning, "Current instruction")
								})),
								layout.Rigid(cell(font.Normal, fmt.Sprintf("0x%-10x ", in.Addr), addrColor)),
								// Shares, so long opcodes cannot push the instruction out.
								layout.Flexed(0.5, insn),
								layout.Flexed(0.2, side),
								layout.Flexed(0.3, cell(font.Normal, in.Opcodes, sideColor)),
								column(m.actions, button(&r.setPC, 18, "Set next instruction", " |→", p.Warning)),
								column(m.actions, button(&r.run, 18, "Run to here", " →|", p.Accent)),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									// The width is reserved on every row to keep the columns aligned.
									const width = unit.Dp(18)
									if !in.HasTarget && !in.HasRef && in.Symbol == "" {
										return layout.Dimensions{Size: image.Pt(gtx.Dp(width), 0)}
									}
									return s.rowButton(gtx, &r.follow, width, "Follow", cell(font.Bold, " →", sideColor))
								}),
							)
						})
					},
				)
			}),
		)
	})
	if gtx.Focused(&r.click) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
	}
	return dims
}
