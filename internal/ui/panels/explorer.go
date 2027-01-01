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
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/font"
	"gioui.org/io/event"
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

type explorerTab uint8

const (
	explorerTabFiles explorerTab = iota
	explorerTabOutline
	explorerTabSearch
	explorerTabDebug
	explorerTabLearn
)

type explorerMode uint8

const (
	explorerModeNone    explorerMode = iota
	explorerModeNewFile              // picks a template; the file dialog asks for the rest
	explorerModeRenameSymbol
	explorerModeCreateFile // this and the rest come from the context menu; see entryPrompt
	explorerModeCreateFolder
	explorerModeRenameEntry
	explorerModeMoveEntry
	explorerModeDelete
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
	err  error
	done func() // shows what was opened or written, on the frame loop
}

// ExplorerPanel renders the workspace file-tree sidebar and its inline prompts
// (new file template, rename symbol) and context menu, whose actions take names
// typed in the panel. Everything else asks for files and folders with the
// system's file dialog.
//
// All colors and typography are resolved strictly from ResolvedTheme and
// config.SectionWorkspace. Call Close during shutdown so any in-flight native
// file dialog is canceled cleanly without leaking goroutines.
type ExplorerPanel struct {
	list        widget.List
	collapsed   map[string]bool
	rowBtns     map[string]*explorerRowButton
	visibleRows []explorerRow
	// openedSource is set when the user opened or created a source file, until the
	// shell has shown it.
	openedSource bool
	// wanted is set when a tab is to be seen, until the shell has opened the sidebar.
	wanted bool
	// closedPrompt is set when a prompt closes, until the shell has moved the focus
	// it held to the editor.
	closedPrompt bool
	lastRoot     string

	mode        explorerMode
	input       widget.Editor
	focusInput  bool
	templateIdx int
	symbolDoc   string // document of the symbol being renamed
	symbolOff   int    // rune offset of the symbol in symbolDoc
	symbolName  string // current name, shown in the heading
	inlineErr   string
	entry       entryPrompt
	unsaved     int // tabs that the Delete dialog warns about
	promptFrame messageDialog

	menu       components.ContextMenu
	menuRel    string // entry the menu is about; "" for the workspace folder
	menuIsDir  bool
	menuWanted bool // OpenMenu was called
	menuBelow  bool // place the menu below its row once that is laid out
	menuShown  bool // the menu was open in the last frame
	// closedMenu is set when the menu closes without opening a prompt, until the
	// shell has moved the focus it held to the Explorer.
	closedMenu bool
	treeTag    int
	drag       explorerDrag
	bodySize   image.Point // of the tree body
	bodyPad    int         // treeInset in pixels

	btnOpen      widget.Clickable
	btnOpenFile  widget.Clickable
	btnEmptyOpen widget.Clickable
	btnNewFile   widget.Clickable
	btnRefresh   widget.Clickable
	btnSubmit    widget.Clickable
	btnTemplate  widget.Clickable
	btnCancel    widget.Clickable

	// Sidebar mode switcher (Files | Outline | Search | Debug | Learn)
	activeTab       explorerTab
	btnTabFiles     widget.Clickable
	btnTabOutline   widget.Clickable
	btnTabSearch    widget.Clickable
	btnTabLearn     widget.Clickable
	debugList       widget.List
	debugBody       func(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions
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

	dialog     func(ctx context.Context, req filedialog.Request) (string, error)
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
	case explorerTabDebug:
		return &e.debugList
	case explorerTabLearn:
		return &e.learn.list
	default:
		return &e.list
	}
}

// NewExplorerPanel returns an initialized ExplorerPanel ready for layout,
// configured with vertical tree scrolling, single-line submit input, and the
// system's file dialog.
func NewExplorerPanel() *ExplorerPanel {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &ExplorerPanel{
		list:      widget.List{Axis: layout.Vertical},
		collapsed: make(map[string]bool),
		rowBtns:   make(map[string]*explorerRowButton),
		input:     widget.Editor{SingleLine: true, Submit: true},
		dialog:    runPicker,
		baseCtx:   baseCtx,
		cancel:    cancel,
	}
}

// OpenFolder asks for a folder, starting in dir, and opens it as the workspace.
func (e *ExplorerPanel) OpenFolder(ctrl *app.Controller, dir string) {
	req := filedialog.Request{Mode: filedialog.OpenFolder, Title: "Open Workspace Folder", Dir: dir}
	e.pick(ctrl, req, func(path string) (func(), error) {
		ctrl.OpenFolder(path)
		return e.showFiles, nil
	})
}

// OpenFile asks for a file, starting in dir, and opens it. A file outside the
// open folder opens its own folder, and an ELF file is disassembled.
func (e *ExplorerPanel) OpenFile(ctrl *app.Controller, dir string) {
	req := filedialog.Request{Mode: filedialog.OpenFile, Title: "Open File", Dir: dir}
	e.pick(ctrl, req, func(path string) (func(), error) {
		ctrl.OpenPath(path)
		if toolchain.IsELF(path) {
			return nil, nil
		}
		return func() { e.openedSource = true }, nil
	})
}

// BrowseBinary asks for an ELF file, starting in dir, and disassembles it.
func (e *ExplorerPanel) BrowseBinary(ctrl *app.Controller, dir string) {
	req := filedialog.Request{Mode: filedialog.OpenFile, Title: "Open Binary", Dir: dir}
	e.pick(ctrl, req, func(path string) (func(), error) {
		ctrl.OpenBinary(path)
		return nil, nil
	})
}

// SaveAs asks where to save tab id, suggesting its workspace path or title.
func (e *ExplorerPanel) SaveAs(ctrl *app.Controller, root, id, suggested string) {
	e.pick(ctrl, saveRequest("Save As", root, suggested), func(path string) (func(), error) {
		if ctrl.Snapshot().WorkspaceRoot != root {
			return nil, app.ErrFolderChanged // id may name another tab now
		}
		return nil, ctrl.SaveAsFile(id, path)
	})
}

// OpenNewFilePrompt opens the New File dialog, which offers the starter
// templates that a file dialog cannot, with the Empty one selected.
func (e *ExplorerPanel) OpenNewFilePrompt() {
	e.ensureInit()
	e.showPrompt(explorerModeNewFile)
	e.focusInput = true
	e.templateIdx = 0
	e.inlineErr = ""
}

// saveRequest asks for a place to write, starting at rel in the folder root.
func saveRequest(title, root, rel string) filedialog.Request {
	req := filedialog.Request{Mode: filedialog.SaveFile, Title: title, Dir: root}
	if rel != "" {
		req.Name = filepath.Base(rel)
		if root != "" {
			req.Dir = filepath.Join(root, filepath.Dir(rel))
		}
	}
	return req
}

// show brings tab forward, and asks the shell for the sidebar if it is closed.
func (e *ExplorerPanel) show(tab explorerTab) {
	e.activeTab = tab
	e.wanted = true
}

// showFiles brings the Files tab forward, where a new folder shows.
func (e *ExplorerPanel) showFiles() { e.show(explorerTabFiles) }

// OpenRenameSymbolPrompt opens the Rename Symbol dialog prefilled with
// the label at rune offset off of document docID. Submitting renames it across
// the workspace.
func (e *ExplorerPanel) OpenRenameSymbolPrompt(docID string, off int, name string) {
	e.ensureInit()
	e.showPrompt(explorerModeRenameSymbol)
	e.focusInput = true
	e.symbolDoc, e.symbolOff, e.symbolName = docID, off, name
	e.inlineErr = ""
	e.setInputText(name)
}

// OpenSearch switches the Explorer sidebar to the Search tab and focuses the
// workspace search input, optionally seeding query.
func (e *ExplorerPanel) OpenSearch(seed string) {
	e.ensureInit()
	e.show(explorerTabSearch)
	e.focusSearch = true
	if seed != "" {
		e.searchInput.SetText(seed)
	}
}

// showPrompt opens the dialog for mode.
func (e *ExplorerPanel) showPrompt(mode explorerMode) { e.mode = mode }

// ClosePrompt dismisses the open dialog, if any, and its error.
func (e *ExplorerPanel) ClosePrompt() {
	e.closedPrompt = e.closedPrompt || e.mode != explorerModeNone
	e.mode = explorerModeNone
	e.focusInput = false
	e.symbolDoc, e.symbolName = "", ""
	e.entry = entryPrompt{}
	e.inlineErr = ""
}

// Close cancels any open file dialog and waits for its goroutine to exit. Close is idempotent and safe to call on shutdown or in tests.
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
// file dialog result, prunes stale tree-row clickables, and renders the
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

	e.sync(snap)
	if e.btnTabFiles.Clicked(gtx) {
		e.activeTab = explorerTabFiles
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
	if e.activeTab == explorerTabLearn && e.learn.btnLessons.Clicked(gtx) {
		e.learn.armed = actionNone
		e.learn.showCatalog = true
	}
	focused := e.focusedLearn(snap)
	if e.activeTab == explorerTabFiles {
		e.updateTree(gtx, ctrl, snap)
		e.handleToolbar(gtx, ctrl, snap)
		e.syncAndHandleRows(gtx, ctrl, snap)
	} else {
		e.menu.Close()
		e.CancelDrag()
	}
	if e.menuShown && !e.menu.IsOpen() && e.mode == explorerModeNone {
		e.closedMenu = true
	}
	e.menuShown = e.menu.IsOpen()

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
			if e.activeTab == explorerTabDebug {
				if e.debugBody != nil {
					return e.debugBody(gtx, snap)
				}
				return layout.Dimensions{}
			}
			var children []layout.FlexChild
			switch {
			case focused:
				children = []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return e.layoutLearnFocusHeader(gtx, th, snap)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.HDivider(gtx, p.Border)
					}),
				}
			case e.activeTab == explorerTabLearn:
				children = []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return e.layoutHeader(gtx, th, snap)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.HDivider(gtx, p.Border)
					}),
				}
			case e.activeTab == explorerTabFiles:
				children = []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return e.layoutWorkspaceHeader(gtx, th, snap)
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
			default:
				children = []layout.FlexChild{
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

			if e.inlineErr != "" && !e.promptOpen() {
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
	e.debugList.Axis = layout.Vertical
	e.input.SingleLine = true
	e.input.Submit = true
	e.searchInput.SingleLine = true
	e.searchInput.Submit = true
	if e.collapsed == nil {
		e.collapsed = make(map[string]bool)
	}
	if e.rowBtns == nil {
		e.rowBtns = make(map[string]*explorerRowButton)
	}
	if e.dialog == nil {
		e.dialog = runPicker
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

// sync follows a change of the folder, then takes the result of background work.
// The shell calls it while the sidebar is closed, when Layout does not run.
func (e *ExplorerPanel) sync(snap app.StateSnapshot) {
	e.ensureInit()
	if snap.WorkspaceRoot != e.lastRoot {
		clear(e.collapsed)
		e.ClosePrompt()
		e.menu.Close()
		e.CancelDrag()
		e.lastRoot = snap.WorkspaceRoot
	}
	e.drainAsyncPicker()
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
		if !e.promptOpen() {
			e.showFiles() // draws the error
		}
		e.inlineErr = res.err.Error()
		return
	}
	if res.done != nil {
		res.done()
	}
}

func (e *ExplorerPanel) handleToolbar(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) {
	if e.btnOpen.Clicked(gtx) || e.btnEmptyOpen.Clicked(gtx) {
		e.OpenFolder(ctrl, snap.WorkspaceRoot)
	}
	if e.btnOpenFile.Clicked(gtx) {
		e.OpenFile(ctrl, snap.WorkspaceRoot)
	}
	if e.btnNewFile.Clicked(gtx) {
		e.OpenNewFilePrompt()
	}
	if e.btnRefresh.Clicked(gtx) {
		e.Refresh(ctrl, snap)
	}
}

// promptOpen reports whether one of the panel's dialogs is open. The shell draws
// it over the window with layoutPrompt, so it can be used on any tab.
func (e *ExplorerPanel) promptOpen() bool { return e.mode != explorerModeNone }

// updatePrompt handles the input of the open dialog.
func (e *ExplorerPanel) updatePrompt(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) {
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

	if e.btnSubmit.Clicked(gtx) || submitted {
		val := cmp.Or(strings.TrimSpace(e.input.Text()), strings.TrimSpace(submittedText))
		switch e.mode {
		case explorerModeNewFile:
			e.createFile(ctrl, snap.WorkspaceRoot)
		case explorerModeRenameSymbol:
			e.submitRenameSymbol(ctrl, val)
		default:
			e.submitEntry(ctrl, val)
		}
	}
}

// createFile asks where to put a new file made from the selected template. The
// prompt stays open until the file exists.
func (e *ExplorerPanel) createFile(ctrl *app.Controller, root string) {
	tpl := e.selectedTemplateID()
	known, _ := toolchain.TemplateByID(tpl)
	e.pick(ctrl, saveRequest("New File", root, known.DefaultFile), func(path string) (func(), error) {
		return func() {
			e.openedSource = true
			if e.mode == explorerModeNewFile {
				e.ClosePrompt()
			}
		}, ctrl.CreateFileAt(path, tpl)
	})
}

// RequestRename asks for the new name or place of file from in the workspace root,
// or explains inline, when from is "", that a workspace file must be open.
func (e *ExplorerPanel) RequestRename(ctrl *app.Controller, root, from string) {
	if from == "" {
		e.showFiles()
		e.inlineErr = "Open a workspace file to rename."
		return
	}
	e.pick(ctrl, saveRequest("Rename "+filepath.Base(from), root, from), func(path string) (func(), error) {
		if ctrl.Snapshot().WorkspaceRoot != root {
			return nil, app.ErrFolderChanged
		}
		to, ok := workspace.RelInside(root, path)
		if !ok {
			return nil, errors.New("a renamed file must stay in the open folder; use Save As to write it elsewhere")
		}
		return nil, ctrl.RenameFile(from, to)
	})
}

// Refresh rescans the workspace tree, or explains inline that a folder must
// be open first.
func (e *ExplorerPanel) Refresh(ctrl *app.Controller, snap app.StateSnapshot) {
	if snap.WorkspaceRoot == "" {
		e.showFiles()
		e.inlineErr = "Open a folder first to refresh."
		return
	}
	e.inlineErr = ""
	if ctrl != nil {
		ctrl.RefreshWorkspace()
	}
}

func (e *ExplorerPanel) submitRenameSymbol(ctrl *app.Controller, name string) {
	if e.mode != explorerModeRenameSymbol || ctrl == nil {
		return
	}
	if err := ctrl.RenameSymbol(e.symbolDoc, e.symbolOff, name); err != nil {
		e.inlineErr = err.Error()
		return
	}
	e.ClosePrompt()
}

// pick shows the system's file dialog in the background and hands the path chosen
// to use, as background does its work.
func (e *ExplorerPanel) pick(ctrl *app.Controller, req filedialog.Request, use func(path string) (done func(), err error)) {
	e.pickThen(ctrl, req, func(path string, err error) (func(), error) {
		if err != nil {
			return nil, err
		}
		return use(path)
	})
}

// pickThen is pick for callers that show a failure of the dialog themselves: use
// gets it instead of a path. Nothing is called when the user cancels.
func (e *ExplorerPanel) pickThen(ctrl *app.Controller, req filedialog.Request, use func(path string, err error) (done func(), failed error)) {
	e.ensureInit()
	dialog := e.dialog
	e.background(ctrl, func(ctx context.Context) (func(), error) {
		ctx, cancel := context.WithTimeout(ctx, nativePickerTimeout)
		defer cancel()
		path, err := dialog(ctx, req)
		if errors.Is(err, filedialog.ErrCanceled) {
			return nil, nil
		}
		if err != nil {
			err = fmt.Errorf("file dialog: %w", err)
		}
		return use(path, err)
	})
}

// background runs work off the frame loop. The next frame shows its error, or
// runs the function it returns. Only one piece of work runs at a time: while a
// file dialog is open, or a change is being made, background does nothing.
func (e *ExplorerPanel) background(ctrl *app.Controller, work func(ctx context.Context) (done func(), err error)) {
	e.ensureInit()
	if ctrl == nil || !e.pickerBusy.CompareAndSwap(false, true) {
		return
	}
	e.inlineErr = ""

	e.asyncMu.Lock()
	defer e.asyncMu.Unlock()
	if e.asyncClosed {
		e.pickerBusy.Store(false)
		return
	}
	baseCtx := e.baseCtx
	e.wg.Go(func() {
		defer e.pickerBusy.Store(false)
		var res explorerPickerResult
		res.done, res.err = work(baseCtx)
		if baseCtx.Err() != nil {
			return
		}

		e.asyncMu.Lock()
		if !e.asyncClosed {
			e.asyncResult = &res
		}
		e.asyncMu.Unlock()
		if res.err != nil {
			ctrl.AppendLog(fmt.Sprintf("[workspace] %v", res.err))
		}
		ctrl.Redraw()
	})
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
		e.openRow(ctrl, row.node.RelPath)
	}

	if toggledDir {
		rows = e.flattenTree(snap.FileTree)
		e.syncRowButtons(rows)
	}
	e.visibleRows = rows
}

// openRow opens the workspace file rel.
func (e *ExplorerPanel) openRow(ctrl *app.Controller, rel string) {
	if ctrl == nil {
		return
	}
	if err := ctrl.OpenFile(rel); err != nil {
		e.inlineErr = err.Error()
		return
	}
	e.inlineErr = ""
	// An executable went to the disassembly instead.
	e.openedSource = ctrl.Snapshot().ActiveTabID == rel
}

func (e *ExplorerPanel) syncRowButtons(rows []explorerRow) {
	present := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		rel := row.node.RelPath
		present[rel] = struct{}{}
		if _, ok := e.rowBtns[rel]; !ok {
			e.rowBtns[rel] = &explorerRowButton{}
		}
	}
	maps.DeleteFunc(e.rowBtns, func(rel string, _ *explorerRowButton) bool {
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

func (e *ExplorerPanel) focusedLearn(snap app.StateSnapshot) bool {
	return e.activeTab == explorerTabLearn && snap.Tutorial != nil && snap.Tutorial.Active != nil && !e.learn.showCatalog
}

func (e *ExplorerPanel) layoutLearnFocusHeader(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	counter := e.learn.lessonCounterText(snap.Tutorial)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButtonWithIcon(gtx, th, config.SectionWorkspace, &e.learn.btnLessons, components.IconChevronLeft, "Lessons", p.Text, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionWorkspace, font.Normal, counter)
						l.Color = p.TextMuted
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionWorkspace, &e.btnTabFiles, "Files", p.TextMuted, false)
					}),
				)
			})
		},
	)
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

func (e *ExplorerPanel) layoutWorkspaceHeader(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	title := explorerTitle(snap.WorkspaceName)
	refreshAccent := p.TextMuted
	if snap.WorkspaceRoot != "" {
		refreshAccent = p.Text
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return fillMinRect(gtx, p.HeaderBg)
		},
		func(gtx layout.Context) layout.Dimensions {
			gtx = fullWidth(gtx)
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := th.Label(config.SectionWorkspace, font.Bold, title)
						l.Color = p.Text
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnOpen, components.IconFolderOpen, "Open Folder", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(1)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnOpenFile, components.IconFileOpen, "Open File", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(1)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnNewFile, components.IconNewFile, "New File", p.Success, e.mode == explorerModeNewFile)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(1)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactIconButton(gtx, th, config.SectionWorkspace, &e.btnRefresh, components.IconRefresh, "Refresh", refreshAccent, false)
					}),
				)
			})
		},
	)
}

// takeFocus moves the focus to the prompt's first control once it is on screen.
func (e *ExplorerPanel) takeFocus(gtx layout.Context, tag event.Tag) {
	if e.focusInput && gtx.Enabled() {
		e.focusInput = false
		gtx.Execute(key.FocusCmd{Tag: tag})
	}
}

func (e *ExplorerPanel) layoutTreeBody(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	if snap.FileTree == nil {
		return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(12), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := th.Label(config.SectionWorkspace, font.Normal, "No folder open. Click Open Folder or launch with ayra-ide <folder>.")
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

	return e.trackTree(gtx, th, func(gtx layout.Context) layout.Dimensions {
		return e.layoutTree(gtx, th, snap)
	})
}

func (e *ExplorerPanel) layoutTree(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	if len(e.visibleRows) == 0 {
		return layout.Inset{Top: unit.Dp(10), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := th.Label(config.SectionWorkspace, font.Normal, "Folder is empty. Right-click to create a file.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}

	return layout.Inset{Top: treeInset, Bottom: treeInset}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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

	dropDir, dropping := e.dropDir()
	ringed := gtx.Focused(&btn.Clickable) || (e.menu.IsOpen() && e.menuRel == node.RelPath) || (dropping && dropDir == node.RelPath)
	active := !node.IsDir && node.RelPath == snap.ActiveRelPath
	bg := p.PanelBg
	switch {
	case active:
		bg = p.SelectionBg
	case btn.Hovered():
		bg = p.HeaderBg
	}

	dims := btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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

				if ringed {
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
	btn.size = dims.Size
	return dims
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
var runPicker = filedialog.Pick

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
