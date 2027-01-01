package panels

import (
	"fmt"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (e *ExplorerPanel) layoutModeTabs(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				seg := func(btn *widget.Clickable, label string, tab explorerTab) layout.Widget {
					return func(gtx layout.Context) layout.Dimensions {
						return components.SegmentedItem(gtx, th, config.SectionWorkspace, btn, label, e.activeTab == tab, true)
					}
				}
				if gtx.Constraints.Max.X < gtx.Dp(unit.Dp(176)) {
					return components.Flow(gtx, 2,
						func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnTabFiles, "Files", p.Accent, e.activeTab == explorerTabFiles)
						},
						func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnTabOutline, "Outline", p.Accent, e.activeTab == explorerTabOutline)
						},
						func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnTabSearch, "Search", p.Accent, e.activeTab == explorerTabSearch)
						})
				}
				return components.SegmentedGroup(gtx, th,
					seg(&e.btnTabFiles, "Files", explorerTabFiles),
					seg(&e.btnTabOutline, "Outline", explorerTabOutline),
					seg(&e.btnTabSearch, "Search", explorerTabSearch))
			})
		},
	)
}

func (e *ExplorerPanel) layoutOutlineBody(gtx layout.Context, ctrl *app.Controller, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	if snap.ActiveTabID != e.outlineDocID || snap.ActiveContent != e.outlineContent || snap.Assembler != e.outlineAsm {
		e.outlineDocID = snap.ActiveTabID
		e.outlineContent = snap.ActiveContent
		e.outlineAsm = snap.Assembler
		e.outlineSyms = lang.ExtractOutline(snap.ActiveTabID, snap.ActiveContent, string(snap.Assembler))
	}
	if len(e.outlineSyms) == 0 {
		return layout.Inset{Top: unit.Dp(12), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, "No sections, labels, or macros in active file.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	for len(e.outlineRows) < len(e.outlineSyms) {
		e.outlineRows = append(e.outlineRows, widget.Clickable{})
	}
	for i, sym := range e.outlineSyms {
		if e.outlineRows[i].Clicked(gtx) {
			ctrl.RevealLocation(snap.ActiveTabID, sym.Line, sym.Col)
		}
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(th.Material, &e.outlineList).Layout(gtx, len(e.outlineSyms), func(gtx layout.Context, i int) layout.Dimensions {
			sym := e.outlineSyms[i]
			btn := &e.outlineRows[i]
			leftPad := unit.Dp(4)
			kindTag := "lbl"
			nameColor := p.Label
			weight := font.Normal
			switch sym.Kind {
			case lang.SymbolSection:
				kindTag = "sec"
				nameColor = p.Directive
				weight = font.Bold
			case lang.SymbolLocalLabel:
				leftPad = unit.Dp(16)
				kindTag = "loc"
				nameColor = p.Text
			case lang.SymbolMacro:
				leftPad = unit.Dp(12)
				kindTag = "mac"
				nameColor = p.Mnemonic
			case lang.SymbolEqu:
				leftPad = unit.Dp(12)
				kindTag = "equ"
				nameColor = p.Number
			default:
				leftPad = unit.Dp(12)
			}
			return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: leftPad, Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, kindTag)
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, weight, sym.Name)
							l.Color = nameColor
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, fmt.Sprintf(":%d", sym.Line))
							l.Color = p.TextMuted
							return l.Layout(gtx)
						}),
					)
				})
			})
		})
	})
}

func (e *ExplorerPanel) layoutSearchBody(gtx layout.Context, ctrl *app.Controller, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	if e.focusSearch {
		e.focusSearch = false
		gtx.Execute(key.FocusCmd{Tag: &e.searchInput})
	}
	runSearch := func() {
		ctrl.SearchWorkspace(e.searchInput.Text(), lang.SearchOptions{
			CaseSensitive: e.searchCase,
			WholeWord:     e.searchWord,
			Regex:         e.searchRegex,
		})
	}
	for {
		ev, ok := e.searchInput.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			runSearch()
		}
	}
	if e.btnSearchCase.Clicked(gtx) {
		e.searchCase = !e.searchCase
		runSearch()
	}
	if e.btnSearchWord.Clicked(gtx) {
		e.searchWord = !e.searchWord
		runSearch()
	}
	if e.btnSearchRegex.Clicked(gtx) {
		e.searchRegex = !e.searchRegex
		runSearch()
	}
	if e.btnSearchGo.Clicked(gtx) {
		runSearch()
	}
	if e.btnSearchClear.Clicked(gtx) {
		e.searchInput.SetText("")
		ctrl.ClearWorkspaceSearch()
	}

	status := ""
	statusColor := p.TextMuted
	switch {
	case snap.SearchBusy:
		status = "Searching…"
	case snap.SearchErr != "":
		status = snap.SearchErr
		statusColor = p.Danger
	case snap.SearchTruncated:
		status = fmt.Sprintf("%d+ matches (truncated)", len(snap.SearchResults))
	case snap.SearchQuery != "":
		status = fmt.Sprintf("%d match(es)", len(snap.SearchResults))
	}

	for len(e.searchMatchRows) < len(snap.SearchResults) {
		e.searchMatchRows = append(e.searchMatchRows, widget.Clickable{})
	}
	for i, m := range snap.SearchResults {
		if e.searchMatchRows[i].Clicked(gtx) {
			ctrl.RevealLocation(m.DocID, m.Match.Line, m.Match.Col)
		}
	}

	return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.TextField(gtx, th, config.SectionWorkspace, &e.searchInput, "Search workspace…")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSearchCase, "Aa", p.Accent, e.searchCase)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSearchWord, "W", p.Accent, e.searchWord)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSearchRegex, ".*", p.Accent, e.searchRegex)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSearchGo, "Go", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSearchClear, "Clear", p.TextMuted, false)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if status == "" {
					return layout.Dimensions{}
				}
				l := th.Label(config.SectionWorkspace, font.Normal, status)
				l.Color = statusColor
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(th.Material, &e.searchList).Layout(gtx, len(snap.SearchResults), func(gtx layout.Context, i int) layout.Dimensions {
					m := snap.SearchResults[i]
					btn := &e.searchMatchRows[i]
					loc := fmt.Sprintf("%s:%d", m.RelPath, m.Match.Line)
					return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := th.Label(config.SectionWorkspace, font.SemiBold, loc)
									l.Color = p.Accent
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := th.Label(config.SectionEditor, font.Normal, m.Match.LineText)
									l.Color = p.Text
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
							)
						})
					})
				})
			}),
		)
	})
}
