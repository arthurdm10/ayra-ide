package panels

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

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

const nativePickerTimeout = 5 * time.Minute

var errPickerCanceled = errors.New("selection canceled")

type explorerTab uint8

const (
	explorerTabFiles explorerTab = iota
	explorerTabOutline
	explorerTabSearch
	explorerTabLearn
)

type explorerMode uint8

const (
	explorerModeNone explorerMode = iota
	explorerModeOpenFolder
	explorerModeNewFile
	explorerModeRename
	explorerModeSaveAs
	explorerModeRenameSymbol
	explorerModeOpenBinary
)

type explorerRow struct {
	node  *workspace.FileNode
	depth int
}

type explorerTemplateOption struct {
	id    string
	label string
}

type explorerPickerResult struct {
	path   string
	binary bool // a file to disassemble, not a folder
	err    error
}

// ExplorerPanel renders the workspace file-tree sidebar, inline folder/file
// prompts (open folder, new file with starter templates, rename active file),
// and asynchronous native directory picker integration.
//
// All colors and typography are resolved strictly from ResolvedTheme and
// config.SectionWorkspace. Call Close during shutdown so any in-flight native
// folder picker subprocess is canceled cleanly without leaking goroutines.
type ExplorerPanel struct {
	list        widget.List
	collapsed   map[string]bool
	rowBtns     map[string]*widget.Clickable
	visibleRows []explorerRow
	// openedSource is set when the user opened or created a source file, until the
	// shell has shown it.
	openedSource bool
	// closedRename is set when the Rename Symbol prompt closes, until the shell has
	// given the focus back to the editor it was opened from.
	closedRename bool
	lastRoot     string

	mode        explorerMode
	input       widget.Editor
	focusInput  bool
	templateIdx int
	renameFrom  string
	saveAsID    string
	symbolDoc   string // document of the symbol being renamed
	symbolOff   int    // rune offset of the symbol in symbolDoc
	symbolName  string // current name, shown in the heading
	inlineErr   string

	btnOpen      widget.Clickable
	btnEmptyOpen widget.Clickable
	btnNewFile   widget.Clickable
	btnRename    widget.Clickable
	btnRefresh   widget.Clickable
	btnSubmit    widget.Clickable
	btnBrowse    widget.Clickable
	btnTemplate  widget.Clickable
	btnCancel    widget.Clickable

	// Sidebar mode switcher (Files | Outline | Search | Learn)
	activeTab       explorerTab
	returnTab       explorerTab // where ClosePrompt goes back to
	btnTabFiles     widget.Clickable
	btnTabOutline   widget.Clickable
	btnTabSearch    widget.Clickable
	btnTabLearn     widget.Clickable
	learn           LearnPanel
	outlineList     widget.List
	outlineDocID    string
	outlineContent  string
	outlineAsm      toolchain.Kind
	outlineSyms     []lang.Symbol
	outlineRows     []widget.Clickable
	searchInput     widget.Editor
	focusSearch     bool
	searchCase      bool
	searchWord      bool
	searchRegex     bool
	btnSearchCase   widget.Clickable
	btnSearchWord   widget.Clickable
	btnSearchRegex  widget.Clickable
	btnSearchGo     widget.Clickable
	btnSearchClear  widget.Clickable
	searchList      widget.List
	searchMatchRows []widget.Clickable

	pickFolder func(ctx context.Context) (string, error)
	pickFile   func(ctx context.Context, dir string) (string, error)
	pickerBusy atomic.Bool

	asyncMu     sync.Mutex
	asyncClosed bool
	baseCtx     context.Context
	cancel      context.CancelFunc
	asyncResult *explorerPickerResult
	wg          sync.WaitGroup
}

// activeList returns the scroll list of the sidebar tab on screen, so panel
// focus keys scroll what the user sees.
func (e *ExplorerPanel) activeList() *widget.List {
	switch e.activeTab {
	case explorerTabOutline:
		return &e.outlineList
	case explorerTabSearch:
		return &e.searchList
	case explorerTabLearn:
		return &e.learn.list
	default:
		return &e.list
	}
}

// NewExplorerPanel returns an initialized ExplorerPanel ready for layout,
// configured with vertical tree scrolling, single-line submit input, and the
// native Linux folder picker (zenity/kdialog).
func NewExplorerPanel() *ExplorerPanel {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &ExplorerPanel{
		list:       widget.List{Axis: layout.Vertical},
		collapsed:  make(map[string]bool),
		rowBtns:    make(map[string]*widget.Clickable),
		input:      widget.Editor{SingleLine: true, Submit: true},
		pickFolder: pickFolderNative,
		pickFile:   pickFileNative,
		baseCtx:    baseCtx,
		cancel:     cancel,
	}
}

// OpenFolderPrompt opens the inline Open Folder prompt prefilled with
// currentRoot and clears any prior inline error.
func (e *ExplorerPanel) OpenFolderPrompt(currentRoot string) {
	e.ensureInit()
	e.showPrompt(explorerModeOpenFolder)
	e.focusInput = true
	e.renameFrom = ""
	e.inlineErr = ""
	e.setInputText(strings.TrimSpace(currentRoot))
}

// BrowseBinary asks for an ELF file in the system's file dialog, which starts in
// dir, and disassembles it. Without a working dialog it opens OpenBinaryPrompt.
func (e *ExplorerPanel) BrowseBinary(ctrl *app.Controller, dir string) {
	e.ensureInit()
	pick := e.pickFile
	e.startAsyncBrowse(ctrl, true, func(ctx context.Context) (string, error) { return pick(ctx, dir) })
}

// OpenBinaryPrompt opens the inline Open Binary prompt, which takes the path of
// an ELF file to disassemble.
func (e *ExplorerPanel) OpenBinaryPrompt() {
	e.ensureInit()
	e.showPrompt(explorerModeOpenBinary)
	e.focusInput = true
	e.renameFrom = ""
	e.inlineErr = ""
	e.setInputText("")
}

// OpenNewFilePrompt opens the inline New File prompt with an empty relative
// path input and the Empty template selected.
func (e *ExplorerPanel) OpenNewFilePrompt() {
	e.ensureInit()
	e.showPrompt(explorerModeNewFile)
	e.focusInput = true
	e.renameFrom = ""
	e.templateIdx = 0
	e.inlineErr = ""
	e.setInputText("")
}

// OpenRenamePrompt opens the inline Rename prompt prefilled with relPath.
// Passing an empty path leaves the prompt closed and sets an inline error.
func (e *ExplorerPanel) OpenRenamePrompt(relPath string) {
	e.ensureInit()
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" {
		e.activeTab = explorerTabFiles
		e.mode = explorerModeNone
		e.focusInput = false
		e.renameFrom = ""
		e.inlineErr = "Open a workspace file to rename."
		return
	}
	e.showPrompt(explorerModeRename)
	e.focusInput = true
	e.renameFrom = trimmed
	e.saveAsID = ""
	e.inlineErr = ""
	e.setInputText(trimmed)
}

// OpenRenameSymbolPrompt opens the inline Rename Symbol prompt prefilled with
// the label at rune offset off of document docID. Submitting renames it across
// the workspace.
func (e *ExplorerPanel) OpenRenameSymbolPrompt(docID string, off int, name string) {
	e.ensureInit()
	e.showPrompt(explorerModeRenameSymbol)
	e.focusInput = true
	e.renameFrom = ""
	e.saveAsID = ""
	e.symbolDoc, e.symbolOff, e.symbolName = docID, off, name
	e.inlineErr = ""
	e.setInputText(name)
}

// OpenSaveAsPrompt opens the inline Save As prompt for tab id, prefilled with
// suggested (its relative path or scratch title).
func (e *ExplorerPanel) OpenSaveAsPrompt(id, suggested string) {
	e.ensureInit()
	e.showPrompt(explorerModeSaveAs)
	e.focusInput = true
	e.renameFrom = ""
	e.saveAsID = id
	e.inlineErr = ""
	e.setInputText(strings.TrimSpace(suggested))
}

// OpenSearch switches the Explorer sidebar to the Search tab and focuses the
// workspace search input, optionally seeding query.
func (e *ExplorerPanel) OpenSearch(seed string) {
	e.ensureInit()
	e.activeTab = explorerTabSearch
	e.focusSearch = true
	if seed != "" {
		e.searchInput.SetText(seed)
	}
}

// showPrompt switches to prompt mode on the Files tab, which draws the prompts,
// and notes the tab that ClosePrompt returns to.
func (e *ExplorerPanel) showPrompt(mode explorerMode) {
	if e.mode == explorerModeNone || e.activeTab != explorerTabFiles {
		e.returnTab = e.activeTab
	}
	e.activeTab = explorerTabFiles
	e.mode = mode
}

// ClosePrompt dismisses any active inline action bar, clears transient prompt
// error state, and returns to the tab the prompt was opened from.
func (e *ExplorerPanel) ClosePrompt() {
	if e.mode != explorerModeNone && e.activeTab == explorerTabFiles {
		e.activeTab = e.returnTab
	}
	e.closedRename = e.closedRename || e.mode == explorerModeRenameSymbol
	e.mode = explorerModeNone
	e.focusInput = false
	e.renameFrom = ""
	e.saveAsID = ""
	e.symbolDoc, e.symbolName = "", ""
	e.inlineErr = ""
}

// Close cancels any in-flight native folder picker goroutine and waits for it
// to exit. Close is idempotent and safe to call on shutdown or in tests.
func (e *ExplorerPanel) Close() {
	e.asyncMu.Lock()
	e.asyncClosed = true
	e.asyncResult = nil
	cancel := e.cancel
	e.asyncMu.Unlock()

	if cancel != nil {
		cancel()
	}
	e.wg.Wait()
}

// Layout handles Explorer button/input interactions, drains any asynchronous
// folder picker result, prunes stale tree-row clickables, and renders the
// full-height workspace sidebar panel.
func (e *ExplorerPanel) Layout(
	gtx layout.Context,
	ctrl *app.Controller,
	th *uitheme.ResolvedTheme,
	snap app.StateSnapshot,
) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	e.ensureInit()

	if snap.WorkspaceRoot != e.lastRoot {
		clear(e.collapsed)
		if e.mode == explorerModeNewFile || e.mode == explorerModeRename || e.mode == explorerModeSaveAs || e.mode == explorerModeRenameSymbol {
			e.ClosePrompt()
		}
		e.lastRoot = snap.WorkspaceRoot
	}

	e.drainAsyncPicker()
	if e.btnTabFiles.Clicked(gtx) {
		e.activeTab = explorerTabFiles
		e.returnTab = explorerTabFiles
	}
	if e.btnTabOutline.Clicked(gtx) {
		e.activeTab = explorerTabOutline
	}
	if e.btnTabSearch.Clicked(gtx) {
		e.activeTab = explorerTabSearch
		e.focusSearch = true
	}
	if e.btnTabLearn.Clicked(gtx) {
		e.activeTab = explorerTabLearn
	}
	if e.activeTab == explorerTabFiles {
		e.handleToolbarAndPrompt(gtx, ctrl, snap)
		e.syncAndHandleRows(gtx, ctrl, snap)
	}

	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	if gtx.Constraints.Max.Y > 0 && gtx.Constraints.Max.Y < math.MaxInt/2 {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
	}

	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return e.layoutHeader(gtx, th, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return e.layoutModeTabs(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
			}

			if e.activeTab == explorerTabOutline {
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return e.layoutOutlineBody(gtx, ctrl, th, snap)
				}))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}
			if e.activeTab == explorerTabSearch {
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return e.layoutSearchBody(gtx, ctrl, th, snap)
				}))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}
			if e.activeTab == explorerTabLearn {
				children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return e.learn.layout(gtx, ctrl, th, snap)
				}))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}

			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return e.layoutActionBar(gtx, th, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
			)

			if e.mode != explorerModeNone {
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return e.layoutInlinePrompt(gtx, th)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.HDivider(gtx, p.Border)
					}),
				)
			}

			if e.inlineErr != "" {
				errMsg := e.inlineErr
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, font.Normal, errMsg)
							l.Color = p.Danger
							return l.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.HDivider(gtx, p.Border)
					}),
				)
			}

			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return e.layoutTreeBody(gtx, th, snap)
			}))

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		},
	)
}

func (e *ExplorerPanel) ensureInit() {
	e.list.Axis = layout.Vertical
	e.outlineList.Axis = layout.Vertical
	e.searchList.Axis = layout.Vertical
	e.input.SingleLine = true
	e.input.Submit = true
	e.searchInput.SingleLine = true
	e.searchInput.Submit = true
	if e.collapsed == nil {
		e.collapsed = make(map[string]bool)
	}
	if e.rowBtns == nil {
		e.rowBtns = make(map[string]*widget.Clickable)
	}
	if e.pickFolder == nil {
		e.pickFolder = pickFolderNative
	}
	if e.pickFile == nil {
		e.pickFile = pickFileNative
	}
	e.asyncMu.Lock()
	if e.baseCtx == nil && !e.asyncClosed {
		e.baseCtx, e.cancel = context.WithCancel(context.Background())
	}
	e.asyncMu.Unlock()
}

func (e *ExplorerPanel) setInputText(txt string) {
	e.input.SetText(txt)
	n := utf8.RuneCountInString(txt)
	e.input.SetCaret(n, n)
}

func (e *ExplorerPanel) drainAsyncPicker() {
	e.asyncMu.Lock()
	res := e.asyncResult
	e.asyncResult = nil
	e.asyncMu.Unlock()

	if res == nil {
		return
	}
	if res.err != nil {
		if errors.Is(res.err, errPickerCanceled) {
			if !res.binary {
				e.inlineErr = ""
			}
			return
		}
		if res.binary {
			e.OpenBinaryPrompt()
		}
		e.inlineErr = res.err.Error()
		return
	}
	if !res.binary {
		e.returnTab = explorerTabFiles // shows the new folder
	}
	// What was picked is open: its prompt has nothing left to ask.
	if (res.binary && e.mode == explorerModeOpenBinary) || (!res.binary && e.mode == explorerModeOpenFolder) {
		e.ClosePrompt()
	}
}

func (e *ExplorerPanel) handleToolbarAndPrompt(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) {
	if e.btnOpen.Clicked(gtx) || e.btnEmptyOpen.Clicked(gtx) {
		e.OpenFolderPrompt(snap.WorkspaceRoot)
	}
	if e.btnNewFile.Clicked(gtx) {
		e.RequestNewFile(snap)
	}
	if e.btnRename.Clicked(gtx) {
		e.RequestRename(snap)
	}
	if e.btnRefresh.Clicked(gtx) {
		e.Refresh(ctrl, snap)
	}

	if e.mode == explorerModeNone {
		return
	}

	submitted := false
	var submittedText string
	for {
		ev, ok := e.input.Update(gtx)
		if !ok {
			break
		}
		if se, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
			submittedText = se.Text
		}
	}

	if e.btnCancel.Clicked(gtx) {
		e.ClosePrompt()
		return
	}

	if e.mode == explorerModeNewFile && e.btnTemplate.Clicked(gtx) {
		opts := templateOptions()
		if len(opts) > 0 {
			e.templateIdx = (e.templateIdx + 1) % len(opts)
		}
	}

	if e.mode == explorerModeOpenFolder && e.btnBrowse.Clicked(gtx) {
		e.startAsyncBrowse(ctrl, false, e.pickFolder)
		return
	}

	if e.btnSubmit.Clicked(gtx) || submitted {
		val := cmp.Or(strings.TrimSpace(e.input.Text()), strings.TrimSpace(submittedText))
		e.submitPrompt(ctrl, val)
	}
}

// RequestNewFile opens the New File prompt, or explains inline that a folder
// must be open first. The toolbar button and the workspace.newFile command
// share it so both give the same answer.
func (e *ExplorerPanel) RequestNewFile(snap app.StateSnapshot) {
	if snap.WorkspaceRoot == "" {
		e.activeTab = explorerTabFiles
		e.inlineErr = "Open a folder first to create a file."
		return
	}
	e.OpenNewFilePrompt()
}

// RequestRename opens the Rename prompt for the active file, or explains
// inline that a workspace file must be open.
func (e *ExplorerPanel) RequestRename(snap app.StateSnapshot) {
	if snap.ActiveRelPath == "" {
		e.activeTab = explorerTabFiles
		e.inlineErr = "Open a workspace file to rename."
		return
	}
	e.OpenRenamePrompt(snap.ActiveRelPath)
}

// Refresh rescans the workspace tree, or explains inline that a folder must
// be open first.
func (e *ExplorerPanel) Refresh(ctrl *app.Controller, snap app.StateSnapshot) {
	if snap.WorkspaceRoot == "" {
		e.activeTab = explorerTabFiles
		e.inlineErr = "Open a folder first to refresh."
		return
	}
	e.inlineErr = ""
	if ctrl != nil {
		ctrl.RefreshWorkspace()
	}
}

func (e *ExplorerPanel) submitPrompt(ctrl *app.Controller, value string) {
	switch e.mode {
	case explorerModeOpenFolder:
		if value == "" {
			e.inlineErr = "Enter a folder path."
			return
		}
		e.returnTab = explorerTabFiles // shows the new folder
		e.ClosePrompt()
		if ctrl != nil {
			ctrl.OpenFolder(value)
		}
	case explorerModeOpenBinary:
		if value == "" {
			e.inlineErr = "Enter a file path."
			return
		}
		e.ClosePrompt()
		if ctrl != nil {
			ctrl.OpenBinary(value)
		}
	case explorerModeNewFile:
		if value == "" {
			e.inlineErr = "Enter a relative file path."
			return
		}
		if ctrl == nil {
			return
		}
		if err := ctrl.CreateFile(value, e.selectedTemplateID()); err != nil {
			e.inlineErr = err.Error()
			return
		}
		e.openedSource = true
		e.ClosePrompt()
	case explorerModeRename:
		if value == "" {
			e.inlineErr = "Enter a new relative file path."
			return
		}
		if ctrl == nil {
			return
		}
		if err := ctrl.RenameFile(e.renameFrom, value); err != nil {
			e.inlineErr = err.Error()
			return
		}
		e.ClosePrompt()
	case explorerModeRenameSymbol:
		if ctrl == nil {
			return
		}
		if err := ctrl.RenameSymbol(e.symbolDoc, e.symbolOff, value); err != nil {
			e.inlineErr = err.Error()
			return
		}
		e.ClosePrompt()
	case explorerModeSaveAs:
		if value == "" {
			e.inlineErr = "Enter a relative file path."
			return
		}
		if ctrl == nil {
			return
		}
		if err := ctrl.SaveAs(e.saveAsID, value); err != nil {
			e.inlineErr = err.Error()
			return
		}
		e.ClosePrompt()
	}
}

// startAsyncBrowse runs picker in the background and opens what it returns, as a
// binary or as the workspace folder. It does nothing while another dialog is open.
func (e *ExplorerPanel) startAsyncBrowse(ctrl *app.Controller, binary bool, picker func(context.Context) (string, error)) {
	if !e.pickerBusy.CompareAndSwap(false, true) {
		return
	}

	e.asyncMu.Lock()
	if e.asyncClosed {
		e.asyncMu.Unlock()
		e.pickerBusy.Store(false)
		return
	}
	baseCtx := e.baseCtx
	e.wg.Go(func() {
		released := false
		releaseBusy := func() {
			if !released {
				released = true
				e.pickerBusy.Store(false)
			}
		}
		defer releaseBusy()

		ctx, cancel := context.WithTimeout(baseCtx, nativePickerTimeout)
		defer cancel()

		path, err := picker(ctx)

		res := explorerPickerResult{binary: binary}
		switch {
		case err != nil:
			res.err = err
		case strings.TrimSpace(path) == "":
			res.err = errPickerCanceled
		default:
			res.path = path
		}

		e.asyncMu.Lock()
		closed := e.asyncClosed
		if !closed {
			e.asyncResult = &res
		}
		e.asyncMu.Unlock()

		releaseBusy()

		if closed || ctrl == nil {
			return
		}
		if res.err != nil {
			if !errors.Is(res.err, errPickerCanceled) && !errors.Is(res.err, context.Canceled) {
				ctrl.AppendLog(fmt.Sprintf("[workspace] file dialog: %v", res.err))
			}
			return
		}
		if binary {
			ctrl.OpenBinary(res.path)
			return
		}
		ctrl.OpenFolder(res.path)
	})
	e.asyncMu.Unlock()
}

func (e *ExplorerPanel) syncAndHandleRows(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) {
	rows := e.flattenTree(snap.FileTree)
	e.syncRowButtons(rows)

	toggledDir := false
	for _, row := range rows {
		btn := e.rowBtns[row.node.RelPath]
		if !btn.Clicked(gtx) {
			continue
		}
		if row.node.IsDir {
			e.collapsed[row.node.RelPath] = !e.collapsed[row.node.RelPath]
			toggledDir = true
			continue
		}
		if ctrl != nil {
			if err := ctrl.OpenFile(row.node.RelPath); err != nil {
				e.inlineErr = err.Error()
			} else {
				e.inlineErr = ""
				// An executable went to the disassembly instead.
				e.openedSource = ctrl.Snapshot().ActiveTabID == row.node.RelPath
			}
		}
	}

	if toggledDir {
		rows = e.flattenTree(snap.FileTree)
		e.syncRowButtons(rows)
	}
	e.visibleRows = rows
}

func (e *ExplorerPanel) syncRowButtons(rows []explorerRow) {
	present := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		rel := row.node.RelPath
		present[rel] = struct{}{}
		if _, ok := e.rowBtns[rel]; !ok {
			e.rowBtns[rel] = &widget.Clickable{}
		}
	}
	maps.DeleteFunc(e.rowBtns, func(rel string, _ *widget.Clickable) bool {
		_, ok := present[rel]
		return !ok
	})
}

func (e *ExplorerPanel) flattenTree(root *workspace.FileNode) []explorerRow {
	if root == nil || len(root.Children) == 0 {
		return nil
	}
	var out []explorerRow
	var walk func(nodes []*workspace.FileNode, depth int)
	walk = func(nodes []*workspace.FileNode, depth int) {
		for _, n := range nodes {
			if n == nil {
				continue
			}
			out = append(out, explorerRow{node: n, depth: depth})
			if n.IsDir && !e.collapsed[n.RelPath] && len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(root.Children, 0)
	return out
}

// explorerTitle labels the open folder as one: a bare name such as "gas" reads
// as the selected assembler.
func explorerTitle(folder string) string {
	if folder == "" {
		return "No folder open"
	}
	return "Folder: " + folder
}

func (e *ExplorerPanel) layoutHeader(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	title := explorerTitle(snap.WorkspaceName)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(config.SectionWorkspace, font.Bold, title)
				l.Color = p.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		},
	)
}

func (e *ExplorerPanel) layoutActionBar(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	hasWorkspace := snap.WorkspaceRoot != ""
	hasActiveFile := snap.ActiveRelPath != ""

	newFileAccent := p.TextMuted
	if hasWorkspace {
		newFileAccent = p.Success
	}
	renameAccent := p.TextMuted
	if hasActiveFile {
		renameAccent = p.Accent
	}
	refreshAccent := p.TextMuted
	if hasWorkspace {
		refreshAccent = p.Text
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnOpen, "Open", p.Accent, e.mode == explorerModeOpenFolder)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnNewFile, "+File", newFileAccent, e.mode == explorerModeNewFile)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnRename, "Ren", renameAccent, e.mode == explorerModeRename)
					}),
					layout.Flexed(1, flexSpacer),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnRefresh, components.IconRefresh, "Refresh", refreshAccent, false)
					}),
				)
			})
		},
	)
}

func (e *ExplorerPanel) layoutInlinePrompt(gtx layout.Context, th *uitheme.ResolvedTheme) layout.Dimensions {
	p := th.Palette

	var heading, hint, submitLabel string
	switch e.mode {
	case explorerModeOpenFolder:
		heading = "Open Folder"
		hint = "/path/to/folder"
		submitLabel = "Go"
	case explorerModeOpenBinary:
		heading = "Open Binary"
		hint = "/path/to/binary"
		submitLabel = "Open"
	case explorerModeNewFile:
		heading = "New File"
		hint = "src/helper.s"
		submitLabel = "Create"
	case explorerModeRename:
		heading = "Rename " + e.renameFrom
		hint = "new/path.s"
		submitLabel = "Rename"
	case explorerModeRenameSymbol:
		heading = "Rename symbol " + e.symbolName
		hint = "new_name"
		submitLabel = "Rename"
	case explorerModeSaveAs:
		heading = "Save as"
		hint = "new/path.s"
		submitLabel = "Save"
	default:
		return layout.Dimensions{}
	}

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionWorkspace, font.SemiBold, heading)
						l.Color = p.TextMuted
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx = fullWidth(gtx)
						dims := components.TextField(gtx, th, config.SectionWorkspace, &e.input, hint)
						if e.focusInput && gtx.Enabled() {
							e.focusInput = false
							gtx.Execute(key.FocusCmd{Tag: &e.input})
						}
						return dims
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(5)}.Layout),
				}

				if e.mode == explorerModeNewFile {
					tpl := e.selectedTemplate()
					rows = append(rows,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnTemplate, "Tpl: "+tpl.label, p.Directive, false)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(5)}.Layout),
					)
				}

				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					btnChildren := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnSubmit, submitLabel, p.Success, true)
						}),
					}
					if e.mode == explorerModeOpenFolder {
						browseLabel := "Browse"
						if e.pickerBusy.Load() {
							browseLabel = "Browse…"
						}
						btnChildren = append(btnChildren,
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnBrowse, browseLabel, p.Accent, false)
							}),
						)
					}
					btnChildren = append(btnChildren,
						layout.Flexed(1, flexSpacer),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnCancel, components.IconClose, "Cancel", p.TextMuted, false)
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, btnChildren...)
				}))

				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
	)
}

func (e *ExplorerPanel) layoutTreeBody(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	if snap.FileTree == nil {
		return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.Normal, "No folder open. Click Open or launch with ayra-ide <folder>.")
					l.Color = p.TextMuted
					return l.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnEmptyOpen, "Open Folder", p.Accent, true)
				}),
			)
		})
	}

	if len(e.visibleRows) == 0 {
		return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, "Folder is empty. Click +File to create a file.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(th.Material, &e.list).Layout(gtx, len(e.visibleRows), func(gtx layout.Context, i int) layout.Dimensions {
			return e.layoutTreeRow(gtx, th, snap, e.visibleRows[i])
		})
	})
}

func (e *ExplorerPanel) layoutTreeRow(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	snap app.StateSnapshot,
	row explorerRow,
) layout.Dimensions {
	p := th.Palette
	node := row.node
	btn := e.rowBtns[node.RelPath]
	if btn == nil {
		return layout.Dimensions{}
	}

	active := !node.IsDir && node.RelPath == snap.ActiveRelPath
	bg := p.PanelBg
	switch {
	case active:
		bg = p.SelectionBg
	case btn.Hovered():
		bg = p.HeaderBg
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Min
				if sz.X <= 0 || sz.Y <= 0 {
					return layout.Dimensions{Size: sz}
				}
				bgStack := clip.Rect{Max: sz}.Push(gtx.Ops)
				paint.ColorOp{Color: bg}.Add(gtx.Ops)
				paint.PaintOp{}.Add(gtx.Ops)
				bgStack.Pop()

				if gtx.Focused(btn) {
					strokeInsetRect(gtx.Ops, sz, max(gtx.Dp(th.FocusRingWidth), 1), p.FocusRing)
				}
				return layout.Dimensions{Size: sz}
			},
			func(gtx layout.Context) layout.Dimensions {
				gtx = fullWidth(gtx)
				leftPad := unit.Dp(8) + unit.Dp(float32(row.depth)*12)
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: leftPad, Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if node.IsDir {
						chevron := components.IconTreeExpanded
						if e.collapsed[node.RelPath] {
							chevron = components.IconTreeCollapsed
						}
						iconSz := th.Section(config.SectionWorkspace).Size * 1.15
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.DrawIcon(gtx, chevron, iconSz, p.TextMuted)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								l := th.Label(config.SectionWorkspace, font.SemiBold, node.Name)
								l.Color = p.Text
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
						)
					}

					nameWeight := font.Normal
					if active {
						nameWeight = font.SemiBold
					}
					nameColor := p.TextMuted
					if node.IsAsm || active {
						nameColor = p.Text
					}

					badgeText, badgeBg, badgeFg := fileRowBadge(node, snap, p)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := th.Label(config.SectionWorkspace, nameWeight, node.Name)
							l.Color = nameColor
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if badgeText == "" {
								return layout.Dimensions{}
							}
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, th, config.SectionWorkspace, badgeText, badgeBg, badgeFg)
							})
						}),
					)
				})
			},
		)
	})
}

func fileRowBadge(node *workspace.FileNode, snap app.StateSnapshot, p config.Palette) (text string, bg, fg color.NRGBA) {
	if node == nil || node.IsDir || !node.IsAsm {
		return "", color.NRGBA{}, color.NRGBA{}
	}
	if snap.Project.EntryFile != "" && node.RelPath == snap.Project.EntryFile {
		return "ENTRY", p.Accent, p.Bg
	}
	if strings.EqualFold(filepath.Ext(node.Name), ".inc") {
		return "INC", p.HeaderBg, p.Directive
	}
	return "ASM", p.HeaderBg, p.Accent
}

func (e *ExplorerPanel) selectedTemplate() explorerTemplateOption {
	opts := templateOptions()
	if len(opts) == 0 {
		return explorerTemplateOption{label: "Empty"}
	}
	idx := ((e.templateIdx % len(opts)) + len(opts)) % len(opts)
	return opts[idx]
}

func (e *ExplorerPanel) selectedTemplateID() string {
	return e.selectedTemplate().id
}

func templateOptions() []explorerTemplateOption {
	tpls := toolchain.Templates()
	opts := make([]explorerTemplateOption, 0, 1+len(tpls))
	opts = append(opts, explorerTemplateOption{id: "", label: "Empty"})
	for _, tpl := range tpls {
		opts = append(opts, explorerTemplateOption{
			id:    tpl.ID,
			label: tpl.Name,
		})
	}
	return opts
}

// runPicker shows the system's file dialog; tests replace it.
var runPicker = pickNative

func pickFolderNative(ctx context.Context) (string, error) { return runPicker(ctx, "", false) }

func pickFileNative(ctx context.Context, dir string) (string, error) {
	return runPicker(ctx, dir, true)
}

// pickNative runs zenity or kdialog directly, without a shell, to choose a file
// or a folder, starting in dir when it is set.
func pickNative(ctx context.Context, dir string, file bool) (string, error) {
	kind := "folder"
	if file {
		kind = "file"
	}
	var cmd *exec.Cmd
	for _, tool := range []string{"zenity", "kdialog"} {
		if bin, err := exec.LookPath(tool); err == nil {
			cmd = exec.CommandContext(ctx, bin, pickerArgs(tool, dir, file)...)
			break
		}
	}
	if cmd == nil {
		return "", fmt.Errorf("no native %[1]s picker found (install zenity or kdialog, or enter a %[1]s path)", kind)
	}

	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 1 {
			return "", errPickerCanceled
		}
		return "", fmt.Errorf("%s picker failed: %w", kind, err)
	}

	path := strings.TrimRight(string(out), "\r\n")
	if strings.TrimSpace(path) == "" {
		return "", errPickerCanceled
	}
	return path, nil
}

// pickerArgs returns the arguments that make tool ask for a file or a folder.
func pickerArgs(tool, dir string, file bool) []string {
	title := "Open Workspace Folder"
	if file {
		title = "Open Binary"
	}
	if tool == "kdialog" {
		mode := "--getexistingdirectory"
		if file {
			mode = "--getopenfilename"
		}
		return []string{"--title", title, mode, cmp.Or(dir, ".")}
	}
	args := []string{"--file-selection", "--title=" + title}
	if !file {
		args = append(args, "--directory")
	}
	if dir != "" {
		args = append(args, "--filename="+strings.TrimRight(dir, "/")+"/") // the slash opens it instead of selecting it
	}
	return args
}

func fillMinRect(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	sz := gtx.Constraints.Min
	if sz.X <= 0 || sz.Y <= 0 {
		return layout.Dimensions{Size: sz}
	}
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

func strokeInsetRect(ops *op.Ops, sz image.Point, strokePx int, border color.NRGBA) {
	if sz.X <= 0 || sz.Y <= 0 || strokePx <= 0 {
		return
	}
	whalf := (strokePx + 1) / 2
	var rect image.Rectangle
	if sz.X <= 2*whalf || sz.Y <= 2*whalf {
		rect = image.Rectangle{Max: sz}
	} else {
		rect = image.Rect(whalf, whalf, sz.X-whalf, sz.Y-whalf)
	}
	rr := clip.UniformRRect(rect, 0)
	paint.FillShape(ops, border, clip.Stroke{Path: rr.Path(ops), Width: float32(strokePx)}.Op())
}
