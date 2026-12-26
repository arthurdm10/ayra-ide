package panels

import (
	"cmp"
	"fmt"
	"image/color"
	"slices"
	"strings"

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

// binaryView is what the static Disasm tab shows under its header.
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

// binaryKey is what the Overview lines and the filtered items depend on.
type binaryKey struct {
	view  binaryView
	seq   uint64
	query string
}

// shownView is the chosen view, or the listing while there is nothing else to show.
func (s *Shell) shownView(a app.Analysis) binaryView {
	if a.Info == nil || a.Listing == nil {
		return viewListing
	}
	return s.binaryView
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
		s.staticList.ScrollTo(max(a.Selected-3, 0))
	}
	s.binaryView = v
	s.binaryFilter.SetText(query)
	s.binaryList.ScrollTo(0)
}

func (s *Shell) layoutViewTabs(gtx layout.Context, a app.Analysis) layout.Dimensions {
	if a.Listing == nil {
		return layout.Dimensions{}
	}
	p := s.th.Palette
	return layout.Inset{Bottom: unit.Dp(3), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// Scrolls, as the inspector's strip does, when the tabs do not fit.
		return s.viewTabList.Layout(gtx, int(viewCount), func(gtx layout.Context, i int) layout.Dimensions {
			v := binaryView(i)
			return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				// Filled against outlined: the choice does not rest on hue.
				selected := v == s.binaryView
				return components.CompactButton(gtx, s.th, config.SectionEditor, &s.viewTabs[v], viewNames[v], p.Accent, selected)
			})
		})
	})
}

// binaryRowFor returns the slot of list position j. Slots go by position, not by
// item: the items of a filtered list, the references and the hits are sparse,
// and two visible ones could share a slot and lose each other's clicks.
func (s *Shell) binaryRowFor(j int) *staticRow { return pooledRow(&s.binaryRows, j) }

// binaryViewBody handles the clicks of the view's rows, rebuilds its content if
// the view, listing or filter changed, and returns what draws it.
func (s *Shell) binaryViewBody(gtx layout.Context, a app.Analysis, view binaryView) layout.Widget {
	info := a.Info
	// Clicks are read before the items change under the rows.
	for _, j := range s.binaryShownRows {
		r := s.binaryRowFor(j)
		i := r.item
		if !r.click.Clicked(gtx) || s.binaryKey.view != view || s.binaryKey.seq != a.Seq {
			continue
		}
		var err error
		switch {
		case view == viewRefs || view == viewSearch:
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
			gtx.Execute(key.FocusCmd{Tag: s.disasmTag()})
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
		s.filterPasses++
		s.buildBinaryView(info, view, strings.ToLower(k.query))
		if view == viewSearch && k.query != a.Query {
			s.ctrl.SearchBinary(k.query) // the latest query wins
			gtx.Execute(op.InvalidateCmd{})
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

// buildBinaryView fills binaryLines or binaryItems. query is lower case.
func (s *Shell) buildBinaryView(info *toolchain.ELFInfo, view binaryView, query string) {
	s.binaryLines, s.binaryItems = nil, s.binaryItems[:0]
	match := func(i int, text string) {
		if query == "" || strings.Contains(strings.ToLower(text), query) {
			s.binaryItems = append(s.binaryItems, i)
		}
	}
	switch view {
	case viewOverview:
		s.binaryLines = overviewLines(info)
	case viewSymbols:
		s.binaryData = make(map[string]bool, len(info.Sections))
		for _, sec := range slices.Backward(info.Sections) {
			s.binaryData[sec.Name] = !sec.Exec // the first of a name wins
		}
		for i, sym := range info.Symbols {
			match(i, sym.Name)
		}
		for i, name := range info.Imports {
			match(len(info.Symbols)+i, name)
		}
	case viewStrings:
		for i, str := range info.Strings {
			match(i, str.Text)
		}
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
	info := a.Info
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
	n := len(s.binaryItems)
	item := func(j int) (int, string) { return s.binaryItems[j], "" }
	count := fmt.Sprintf("%d shown", n)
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
		if s.binaryData[sym.Section] {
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
