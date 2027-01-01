package panels

import (
	"cmp"
	"context"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// binaryView is what the static Disassembly tab shows under its header.
type binaryView uint8

const (
	viewListing binaryView = iota
	viewGraph              // the control-flow graph around the selection
	viewOverview
	viewSymbols
	viewStrings
	viewRefs   // cross-references to the selected instruction
	viewSearch // search results
	viewCount
)

var viewNames = [viewCount]string{"Listing", "Graph", "Overview", "Symbols", "Strings", "References", "Search"}

var xrefNames = [...]string{toolchain.XrefCall: "call", toolchain.XrefJump: "jump", toolchain.XrefData: "data"}

// binaryKey is what the Overview lines, the search and the last click's message
// depend on.
type binaryKey struct {
	view  binaryView
	seq   uint64
	query string
}

// asyncFilterMin is the list length from which a query is matched off the UI
// thread. A shorter list is done in the frame, so that it never flickers.
const asyncFilterMin = 20_000

// filterKey is what the rows of the Symbols and Strings views depend on.
type filterKey struct {
	view  binaryView
	info  *toolchain.ELFInfo
	query string
}

// filterResult is the rows of one filter pass. It is immutable, and its items
// index into its own key.info, which may be of an earlier file.
type filterResult struct {
	key   filterKey
	items []int           // symbols then imports, or strings, matching the query
	data  map[string]bool // names of the sections that hold no code
}

// binaryRowFilter keeps the rows on screen while their successors are matched
// in the background. It belongs to the UI thread.
type binaryRowFilter struct {
	shown  *filterResult
	want   filterKey            // of the pass under way
	next   <-chan *filterResult // its result; nil when none is under way
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// sync drops the pass under way unless it is for k, takes its result if it is
// there, and starts the pass k needs unless the rows or that pass are already
// for k. redraw is called from another goroutine when a background result is
// ready. It reports whether a pass was started.
func (f *binaryRowFilter) sync(k filterKey, redraw func()) bool {
	if f.next != nil && f.want != k {
		f.stop() // superseded: its result is not shown, even if it is ready
	}
	select {
	case f.shown = <-f.next:
		f.stop()
	default:
	}
	if f.shown != nil && f.shown.key == k {
		return false
	}
	if f.next != nil {
		return false
	}
	n := len(k.info.Symbols) + len(k.info.Imports)
	if k.view == viewStrings {
		n = len(k.info.Strings)
	}
	if k.query == "" || n < asyncFilterMin {
		f.shown = filterRows(context.Background(), k)
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	// Each pass has a channel of its own: a superseded one cannot be received.
	next := make(chan *filterResult, 1)
	f.want, f.next, f.cancel = k, next, cancel
	f.wg.Go(func() {
		if r := filterRows(ctx, k); r != nil {
			next <- r
			redraw()
		}
	})
	return true
}

// stop abandons the pass under way, if any.
func (f *binaryRowFilter) stop() {
	if f.cancel != nil {
		f.cancel()
	}
	f.next, f.cancel = nil, nil
}

// close stops the pass under way and waits for every goroutine to end.
func (f *binaryRowFilter) close() {
	f.stop()
	f.wg.Wait()
}

// filterRows matches k.query, ignoring case. It returns nil once ctx is done.
func filterRows(ctx context.Context, k filterKey) *filterResult {
	r := &filterResult{key: k}
	query := strings.ToLower(k.query)
	seen := 0
	match := func(i int, text string) bool {
		if seen%4096 == 0 && ctx.Err() != nil {
			return false
		}
		seen++
		if query == "" || strings.Contains(strings.ToLower(text), query) {
			r.items = append(r.items, i)
		}
		return true
	}
	info := k.info
	if k.view == viewStrings {
		for i, str := range info.Strings {
			if !match(i, str.Text) {
				return nil
			}
		}
		return r
	}
	r.data = make(map[string]bool, len(info.Sections))
	for _, sec := range slices.Backward(info.Sections) {
		r.data[sec.Name] = !sec.Exec // the first of a name wins
	}
	for i, sym := range info.Symbols {
		if !match(i, sym.Name) {
			return nil
		}
	}
	for i, name := range info.Imports {
		if !match(len(info.Symbols)+i, name) {
			return nil
		}
	}
	return r
}

// shownView is the chosen view, or the listing while there is nothing else to show.
func (s *Shell) shownView(a app.Analysis) binaryView {
	if a.Info == nil || a.Listing == nil {
		return viewListing
	}
	return s.binaryView
}

// scrollStaticTo shows row i of the listing with three rows above it.
func (s *Shell) scrollStaticTo(i int) {
	s.staticList.ScrollTo(max(i-3, 0))
	s.staticFollow = true
}

// staticScrollList is the list that panel scroll keys move in the static state.
func (s *Shell) staticScrollList(snap app.StateSnapshot) *widget.List {
	if s.shownView(snap.Analysis) == viewListing {
		return &s.staticList
	}
	return &s.binaryList
}

func (s *Shell) updateViewTabs(gtx layout.Context, a app.Analysis) {
	for v := range viewCount {
		if s.viewTabs[v].Clicked(gtx) && s.binaryView != v {
			s.showBinaryView(a, v)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// showBinaryView switches to v. The search view gets its query back.
func (s *Shell) showBinaryView(a app.Analysis, v binaryView) {
	query := ""
	if v == viewSearch {
		query = a.Query
	}
	// The listing returns at the instruction the graph was left on.
	if s.binaryView == viewGraph && v == viewListing && a.Selected >= 0 {
		s.scrollStaticTo(a.Selected)
	}
	s.binaryView = v
	s.binaryFilter.SetText(query)
	s.binaryList.ScrollTo(0)
}

func (s *Shell) layoutViewTabs(gtx layout.Context, a app.Analysis) layout.Dimensions {
	if a.Listing == nil {
		return layout.Dimensions{}
	}
	return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return s.layoutViewTabsInline(gtx, a)
	})
}

func (s *Shell) layoutViewTabsInline(gtx layout.Context, a app.Analysis) layout.Dimensions {
	if a.Listing == nil {
		return layout.Dimensions{}
	}
	p := s.th.Palette
	// Scrolls, as the inspector's strip does, when the tabs do not fit.
	return s.viewTabList.Layout(gtx, int(viewCount), func(gtx layout.Context, i int) layout.Dimensions {
		v := binaryView(i)
		return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			// Filled against outlined: the choice does not rest on hue.
			selected := v == s.binaryView
			return components.CompactButton(gtx, s.th, config.SectionEditor, &s.viewTabs[v], viewNames[v], p.Accent, selected)
		})
	})
}

// binaryRowFor returns the slot of list position j. Slots go by position, not by
// item: the items of a filtered list, the references and the hits are sparse,
// and two visible ones could share a slot and lose each other's clicks.
func (s *Shell) binaryRowFor(j int) *staticRow { return pooledRow(&s.binaryRows, j) }

// binaryViewBody handles the clicks of the view's rows, brings its content up to
// the view, listing and filter, and returns what draws it.
func (s *Shell) binaryViewBody(gtx layout.Context, a app.Analysis, view binaryView) layout.Widget {
	info := a.Info
	// Clicks are read before the items change under the rows.
	for _, j := range s.binaryShownRows {
		r := s.binaryRowFor(j)
		i := r.item
		if !r.click.Clicked(gtx) || s.binaryKey.view != view {
			continue
		}
		byInsn := view == viewRefs || view == viewSearch
		// The row was drawn from the listing, or from the filtered rows, which
		// may still be those of the file shown before.
		if byInsn && s.binaryKey.seq != a.Seq || !byInsn && s.rowFilter.shown.key.info != info {
			continue
		}
		var err error
		switch {
		case byInsn:
			err = s.ctrl.GotoInsn(i)
		case view == viewStrings:
			err = s.ctrl.GotoRef(info.Strings[i].Addr)
		case i < len(info.Symbols):
			err = s.ctrl.GotoSymbol(info.Symbols[i])
		default:
			err = s.ctrl.GotoImport(info.Imports[i-len(info.Symbols)])
		}
		s.binaryMsg = ""
		if err != nil {
			s.binaryMsg = err.Error()
		} else {
			gtx.Execute(key.FocusCmd{Tag: &s.mainFocus})
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	s.binaryShownRows = s.binaryShownRows[:0]

	k := binaryKey{view: view, seq: a.Seq}
	if view != viewOverview && view != viewRefs {
		k.query = s.binaryFilter.Text()
	}
	if k != s.binaryKey {
		s.binaryKey, s.binaryMsg = k, ""
		s.binaryLines = nil
		if view == viewOverview {
			s.binaryLines = overviewLines(info)
		}
		if view == viewSearch && k.query != a.Query {
			s.ctrl.SearchBinary(k.query) // the latest query wins
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if view == viewSymbols || view == viewStrings {
		if s.rowFilter.sync(filterKey{view, info, k.query}, s.ctrl.Redraw) {
			s.filterPasses++
		}
	}

	if view == viewOverview {
		return func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &s.binaryList).Layout(gtx, len(s.binaryLines), func(gtx layout.Context, i int) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return s.th.Label(config.SectionEditor, font.Normal, s.binaryLines[i]).Layout(gtx)
				})
			})
		}
	}
	return func(gtx layout.Context) layout.Dimensions {
		return s.layoutBinaryItems(gtx, a, view)
	}
}

func overviewLines(e *toolchain.ELFInfo) []string {
	yes := func(b bool, yes, no string) string {
		if b {
			return yes
		}
		return no
	}
	h := e.Hardening
	pie, nx, relro := yes(e.PIE, "on", "off"), yes(h.NX, "on", "off"), h.RELRO
	if e.Type == "REL" { // decided when it is linked
		pie, nx, relro = "n/a (object file)", "n/a (object file)", "n/a (object file)"
	}
	canary := yes(h.Canary, "on", "off")
	if !h.Canary && len(e.Sections) == 0 {
		canary = "unknown" // no section headers, so no symbols to look in
	}
	lines := []string{
		"Type: " + e.Type,
		fmt.Sprintf("Architecture: %s, %d-bit", e.Machine, e.Class),
		fmt.Sprintf("Entry point: 0x%x", e.Entry),
		"Linkage: " + yes(e.Dynamic, "dynamic", "static, or a library without an interpreter"),
		"Interpreter: " + cmp.Or(e.Interp, "none"),
		"Build ID: " + cmp.Or(e.BuildID, "none"),
		"Symbol table: " + yes(e.Stripped, "stripped", "present"),
		"PIE: " + pie,
		"NX: " + nx,
		"RELRO: " + relro,
		"Stack canary: " + canary,
		"Needed libraries: " + yes(len(e.Needed) == 0, "none", fmt.Sprint(len(e.Needed))),
	}
	for _, name := range e.Needed {
		lines = append(lines, "    "+name)
	}
	return lines
}

// layoutBinaryItems draws a list of the views other than Overview, under the
// filter or query field of those that have one. References and hits are read
// row by row from what the listing and the snapshot already hold.
func (s *Shell) layoutBinaryItems(gtx layout.Context, a app.Analysis, view binaryView) layout.Dimensions {
	p := s.th.Palette
	note := func(txt string, danger bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if txt == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionEditor, font.Normal, txt)
				l.Color = p.TextMuted
				if danger {
					l.Color = p.Danger
				}
				return l.Layout(gtx)
			})
		})
	}
	// The filtered rows, and the file they are of.
	var items []int
	info := a.Info
	count := "Filtering…" // no rows of this view yet
	if found := s.rowFilter.shown; found != nil && found.key.view == view {
		items, info = found.items, found.key.info
		count = fmt.Sprintf("%d shown", len(items))
	}
	n := len(items)
	item := func(j int) (int, string) { return items[j], "" }
	field, failure := "Filter", s.binaryMsg
	partial := ""
	if a.Partial {
		partial = " · partial listing: only the loaded part is covered"
	}
	switch view {
	case viewStrings:
		if info.StringsTruncated {
			count += " · partial: the file has more strings"
		}
	case viewRefs:
		field = ""
		var refs []toolchain.Xref
		count = "Select an instruction in the listing to see what refers to it."
		if sel := a.Selected; sel >= 0 && sel < len(a.Listing.Insns) {
			in := &a.Listing.Insns[sel]
			refs = a.Listing.XrefsTo(in.Addr, in.Section)
			noun := "references"
			if len(refs) == 1 {
				noun = "reference"
			}
			count = fmt.Sprintf("%d %s to 0x%x%s", len(refs), noun, in.Addr, partial)
		}
		n = len(refs)
		item = func(j int) (int, string) { return refs[j].From, xrefNames[refs[j].Kind] }
	case viewSearch:
		field, failure = "Instruction text, or hex:0f ?? 05", cmp.Or(s.binaryMsg, a.SearchErr)
		n = len(a.Hits)
		item = func(j int) (int, string) { return a.Hits[j], "" }
		switch {
		case a.Searching:
			count = "Searching…"
		case a.HitsMore:
			count = fmt.Sprintf("first %d hits, there are more%s", n, partial)
		default:
			count = fmt.Sprintf("%d hits%s", n, partial)
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if field == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.TextField(gtx, s.th, config.SectionEditor, &s.binaryFilter, field)
			})
		}),
		note(count, false),
		note(failure, true),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &s.binaryList).Layout(gtx, n, func(gtx layout.Context, j int) layout.Dimensions {
				i, kind := item(j)
				return s.layoutBinaryRow(gtx, a, view, j, i, kind)
			})
		}),
	)
}

// layoutBinaryRow draws item i at list position j: a string, a symbol, past the symbols an import,
// or for references and hits instruction i, with the kind of reference.
func (s *Shell) layoutBinaryRow(gtx layout.Context, a app.Analysis, view binaryView, j, i int, kind string) layout.Dimensions {
	p := s.th.Palette
	info := a.Info
	if view == viewSymbols || view == viewStrings {
		info = s.rowFilter.shown.key.info
	}
	s.binaryShownRows = append(s.binaryShownRows, j)
	r := s.binaryRowFor(j)
	if r.item != i {
		// Nothing left of the previous item is taken for a click on this one.
		*r = staticRow{index: j, item: i}
	}

	var addr, text, side string
	switch {
	case view == viewRefs || view == viewSearch:
		in := &a.Listing.Insns[i]
		addr, text, side = fmt.Sprintf("0x%-10x ", in.Addr), in.Text, strings.TrimSpace(kind+" "+a.Listing.Sections[in.Section])
	case view == viewStrings:
		str := info.Strings[i]
		addr, text, side = fmt.Sprintf("0x%-10x ", str.Addr), `"`+str.Text+`"`, str.Section
	case i < len(info.Symbols):
		sym := info.Symbols[i]
		kind := "label"
		if sym.Func {
			kind = "func"
		}
		if s.rowFilter.shown.data[sym.Section] {
			kind = "data"
		}
		addr, text, side = fmt.Sprintf("0x%-10x ", sym.Addr), sym.Name, kind+" "+sym.Section
	default:
		addr, text, side = fmt.Sprintf("%-13s", ""), info.Imports[i-len(info.Symbols)], "import"
	}

	cell := func(txt string, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, font.Normal, txt)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		}
	}
	dims := r.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.DescriptionOp("Go to " + text).Add(gtx.Ops)
		gtx = fullWidth(gtx)
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(cell(addr, p.LineNum)),
				layout.Flexed(0.7, cell(text, p.Text)),
				layout.Flexed(0.3, cell(side, p.TextMuted)),
			)
		})
	})
	if gtx.Focused(&r.click) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
	}
	return dims
}

type binaryDockTab uint8

const (
	binaryDockOverview binaryDockTab = iota
	binaryDockSymbols
	binaryDockXrefs
)

// binaryDock holds the state of the adaptive right-hand Binary Context panel
// shown while browsing a static binary in the main panel without an active
// debug session. Its filter, list, and row pool are kept separate from the main
// binary views so both can be rendered in the same frame.
type binaryDock struct {
	showCPU       bool
	tab           binaryDockTab
	btnOverview   widget.Clickable
	btnSymbols    widget.Clickable
	btnXrefs      widget.Clickable
	btnToggleMode widget.Clickable
	list          widget.List
	filter        widget.Editor
	rowFilter     binaryRowFilter
	rows          []staticRow
	shownRows     []int
	key           binaryKey
	lines         []string
	msg           string
}

func (s *Shell) binaryContextAvailable(snap app.StateSnapshot) bool {
	return s.disasmFront &&
		snap.DebugState == app.DebugIdle &&
		staticDisasmShown(snap) &&
		snap.Analysis.Info != nil &&
		snap.Analysis.Listing != nil
}

func (s *Shell) binaryContextActive(snap app.StateSnapshot) bool {
	return s.binaryContextAvailable(snap) && !s.binaryDock.showCPU
}

func (s *Shell) dockRowFor(j int) *staticRow { return pooledRow(&s.binaryDock.rows, j) }

func (s *Shell) layoutBinaryContextDock(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	a := snap.Analysis
	info := a.Info
	d := &s.binaryDock

	if d.btnOverview.Clicked(gtx) {
		d.tab = binaryDockOverview
		d.list.ScrollTo(0)
		d.msg = ""
		gtx.Execute(op.InvalidateCmd{})
	}
	if d.btnSymbols.Clicked(gtx) {
		d.tab = binaryDockSymbols
		d.list.ScrollTo(0)
		d.msg = ""
		gtx.Execute(op.InvalidateCmd{})
	}
	if d.btnXrefs.Clicked(gtx) {
		d.tab = binaryDockXrefs
		d.list.ScrollTo(0)
		d.msg = ""
		gtx.Execute(op.InvalidateCmd{})
	}

	view := viewOverview
	switch d.tab {
	case binaryDockSymbols:
		view = viewSymbols
	case binaryDockXrefs:
		view = viewRefs
	}

	// Drain clicks before updating the cached filter or rows for this frame.
	for _, j := range d.shownRows {
		r := s.dockRowFor(j)
		i := r.item
		if !r.click.Clicked(gtx) || d.key.view != view {
			continue
		}
		if view == viewRefs && d.key.seq != a.Seq {
			continue
		}
		if view == viewSymbols && (d.rowFilter.shown == nil || d.rowFilter.shown.key.info != info) {
			continue
		}
		var err error
		switch {
		case view == viewRefs:
			err = s.ctrl.GotoInsn(i)
		case i < len(info.Symbols):
			err = s.ctrl.GotoSymbol(info.Symbols[i])
		default:
			err = s.ctrl.GotoImport(info.Imports[i-len(info.Symbols)])
		}
		d.msg = ""
		if err != nil {
			d.msg = err.Error()
		} else {
			tag := &s.mainFocus
			if s.cfg.active {
				tag = &s.cfg.tag
			}
			gtx.Execute(key.FocusCmd{Tag: tag})
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	d.shownRows = d.shownRows[:0]

	k := binaryKey{view: view, seq: a.Seq}
	if view == viewSymbols {
		k.query = d.filter.Text()
	}
	if k != d.key {
		d.key, d.msg = k, ""
		d.lines = nil
		if view == viewOverview {
			d.lines = overviewLines(info)
		}
	}
	if view == viewSymbols {
		d.rowFilter.sync(filterKey{viewSymbols, info, k.query}, s.ctrl.Redraw)
	}

	return s.panelFrame(gtx, panelRegisters, &d.list, func(gtx layout.Context) layout.Dimensions {
		components.FillRect(gtx, p.PanelBg)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, p.HeaderBg) },
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := s.th.Label(config.SectionRegisters, font.Bold, "BINARY CONTEXT")
									l.Color = p.TextMuted
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, s.th, config.SectionRegisters, &d.btnToggleMode, "CPU Inspector", p.Text, false)
								}),
							)
						})
					},
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, p.Border)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Background{}.Layout(gtx,
					func(gtx layout.Context) layout.Dimensions { return fillMinRect(gtx, p.HeaderBg) },
					func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return components.Flow(gtx, 4,
								func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, s.th, config.SectionStack, &d.btnOverview, "Overview", p.Accent, d.tab == binaryDockOverview)
								},
								func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, s.th, config.SectionStack, &d.btnSymbols, "Symbols", p.Accent, d.tab == binaryDockSymbols)
								},
								func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, s.th, config.SectionStack, &d.btnXrefs, "XREFs", p.Accent, d.tab == binaryDockXrefs)
								},
							)
						})
					},
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.HDivider(gtx, p.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return s.layoutBinaryContextBody(gtx, a, view)
			}),
		)
	})
}

func (s *Shell) layoutBinaryContextBody(gtx layout.Context, a app.Analysis, view binaryView) layout.Dimensions {
	p := s.th.Palette
	d := &s.binaryDock
	if view == viewOverview {
		return material.List(s.th.Material, &d.list).Layout(gtx, len(d.lines), func(gtx layout.Context, i int) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return s.th.Label(config.SectionEditor, font.Normal, d.lines[i]).Layout(gtx)
			})
		})
	}

	note := func(txt string, danger bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if txt == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := s.th.Label(config.SectionEditor, font.Normal, txt)
				l.Color = p.TextMuted
				if danger {
					l.Color = p.Danger
				}
				return l.Layout(gtx)
			})
		})
	}

	var items []int
	info := a.Info
	count := "Filtering…"
	var refs []toolchain.Xref
	n := 0
	if view == viewSymbols {
		if found := d.rowFilter.shown; found != nil && found.key.view == viewSymbols {
			items, info = found.items, found.key.info
			count = fmt.Sprintf("%d shown", len(items))
		}
		n = len(items)
	} else {
		count = "Select an instruction in the listing or graph to see cross-references."
		if sel := a.Selected; sel >= 0 && sel < len(a.Listing.Insns) {
			in := &a.Listing.Insns[sel]
			refs = a.Listing.XrefsTo(in.Addr, in.Section)
			noun := "references"
			if len(refs) == 1 {
				noun = "reference"
			}
			count = fmt.Sprintf("%d %s to 0x%x", len(refs), noun, in.Addr)
			if a.Partial {
				count += " · partial listing"
			}
		}
		n = len(refs)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if view != viewSymbols {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return components.TextField(gtx, s.th, config.SectionEditor, &d.filter, "Filter")
			})
		}),
		note(count, false),
		note(d.msg, true),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(s.th.Material, &d.list).Layout(gtx, n, func(gtx layout.Context, j int) layout.Dimensions {
				var i int
				kind := ""
				if view == viewRefs {
					i, kind = refs[j].From, xrefNames[refs[j].Kind]
				} else {
					i = items[j]
				}
				return s.layoutBinaryDockRow(gtx, a, info, view, j, i, kind)
			})
		}),
	)
}

func (s *Shell) layoutBinaryDockRow(gtx layout.Context, a app.Analysis, info *toolchain.ELFInfo, view binaryView, j, i int, kind string) layout.Dimensions {
	p := s.th.Palette
	d := &s.binaryDock
	d.shownRows = append(d.shownRows, j)
	r := s.dockRowFor(j)
	if r.item != i {
		*r = staticRow{index: j, item: i}
	}

	var addr, text, side string
	switch {
	case view == viewRefs:
		in := &a.Listing.Insns[i]
		addr, text, side = fmt.Sprintf("0x%-10x ", in.Addr), in.Text, strings.TrimSpace(kind+" "+a.Listing.Sections[in.Section])
	case i < len(info.Symbols):
		sym := info.Symbols[i]
		symKind := "label"
		if sym.Func {
			symKind = "func"
		}
		if d.rowFilter.shown != nil && d.rowFilter.shown.data[sym.Section] {
			symKind = "data"
		}
		addr, text, side = fmt.Sprintf("0x%-10x ", sym.Addr), sym.Name, symKind+" "+sym.Section
	default:
		addr, text, side = fmt.Sprintf("%-13s", ""), info.Imports[i-len(info.Symbols)], "import"
	}

	cell := func(txt string, fg color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionEditor, font.Normal, txt)
			l.Color = fg
			l.MaxLines = 1
			return l.Layout(gtx)
		}
	}
	dims := r.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		semantic.DescriptionOp("Go to " + text).Add(gtx.Ops)
		gtx = fullWidth(gtx)
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(cell(addr, p.LineNum)),
				layout.Flexed(0.7, cell(text, p.Text)),
				layout.Flexed(0.3, cell(side, p.TextMuted)),
			)
		})
	})
	if gtx.Focused(&r.click) {
		strokeInsetRect(gtx.Ops, dims.Size, max(gtx.Dp(s.th.FocusRingWidth), 1), p.FocusRing)
	}
	return dims
}
