package panels

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/filedialog"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/appicon"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"github.com/oligo/gvcode"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
)

// Shell is the top-level Gio UI view for Ayra IDE. It renders the toolbar with
// a persistent syntax-flavor indicator, resizable split panes hosting the
// workspace Explorer sidebar, multi-tab assembly editor with breakpoint gutter,
// register/RFLAGS/stack inspector, console diagnostics panel, status bar, and
// settings modal overlay, delegating all stateful operations and background
// tasks to app.Controller.
//
// Call Close when the host window is destroyed so any background UI worker
// (such as a native folder picker) exits cleanly.
type Shell struct {
	// OnQuit, when set, closes the window after the user confirms quitting
	// from the unsaved-changes prompt.
	OnQuit func()

	ctrl       *app.Controller
	fonts      *uitheme.FontRegistry
	th         *uitheme.ResolvedTheme
	brandIcon  paint.ImageOp
	cfgVersion uint64
	knownFonts int

	explorer        *ExplorerPanel
	rail            activityRail
	sidebarHidden   bool
	inspectorHidden bool
	inspectorNeeded bool // the last frame had a session or binary to inspect
	idleFlagsHint   bool // explain the flags while nothing runs
	explorerFit     splitFit
	editorFit       splitFit
	debugSide       debugSidebar
	tabBar          *components.TabBar
	verticalSplit   *components.SplitPane
	consoleFit      splitFit
	consoleHeader   layout.List // scrolls the header sideways when nothing else fits
	explorerSplit   *components.SplitPane
	editorSplit     *components.SplitPane
	inspectorSplit  *components.SplitPane

	tabEditor                   // of loadedTabID
	hidden       []hiddenEditor // the last shown at the end
	workspaceSeq uint64         // StateSnapshot.WorkspaceSeq of hidden
	focusFrom    *gvcode.Editor // replaced in this frame; its focus is still to move
	bpGutter     *BreakpointGutter
	diagGutter   *DiagnosticGutter
	covGutter    *CoverageGutter
	lstGutter    *ListingGutter
	folds        folding
	settings     *SettingsModal
	themeImport  themeImportDialog // drawn over Settings, which can open it
	palette      *CommandPalette
	bpDialog     *BreakpointDialog
	explain      *ExplainDialog
	// paletteChosen is the command picked in the palette, run at the start of
	// the next frame when the background is no longer disabled.
	paletteChosen app.CommandID
	// focusEditor returns focus to the editor on the next frame after a modal
	// closes, once the background is no longer disabled.
	focusEditor       bool
	unsaved           unsavedPrompt
	loadedDocVersion  uint64
	loadedTextVersion uint64
	loadedTabID       string
	// holdTab keeps the painted tab in the editor, so that the input queued at
	// it is not applied to a tab that was switched to since.
	holdTab bool
	// pasteTab is the tab that asked for the clipboard text still on its way.
	pasteTab            string
	diagVersion         uint64
	revealSeq           uint64
	followed            pausedLine
	tutorialPtr         *app.TutorialState
	tutorialDocID       string
	learnLayout         learnLayout
	showTutorialAnchors bool
	concealingAnchors   bool
	btnToggleAnchors    widget.Clickable
	syntaxFlavor        lang.SyntaxFlavor
	syntaxAsm           toolchain.Kind
	syntaxTokens        []gvsyntax.Token // the highlighting; the editor keeps its own copy
	tokens              []lang.Token     // of tokensText, as tokensAsm reads it
	tokenCache          lang.TokenCache  // holds tokens
	tokensText          string
	tokensAsm           toolchain.Kind

	// Language intelligence state (Milestone 5)
	hoverActive        bool
	hoverDoc           lang.HoverDoc
	hoverPos           image.Point
	gutterTip          gutterTip
	editorVBar         widget.Scrollbar
	editorHBar         widget.Scrollbar
	sigHelpActive      bool
	sigHelpDismissed   bool
	sigHelp            lang.SigHelp // for the caret, if sigHelpFound
	sigHelpFound       bool
	regHighlightFamily string
	regHighlightCount  int
	occurrences        occurrences
	lastCaretStart     int
	lastCaretEnd       int
	lastCaretText      string
	syscallCache       lang.SyscallCache
	syscallHints       []lang.SyscallHint
	textCopy           string // the editor's text as sourceText last copied it
	textBuf            []byte // what sourceText reads the buffer through
	activeSyscallLabel string
	findBar            *FindBar
	appliedFindVer     uint64
	appliedFindCfgVer  uint64
	activeConsoleTab   consoleTab
	btnConsoleTabLogs  widget.Clickable
	btnConsoleTabRefs  widget.Clickable
	refList            widget.List
	refRows            []widget.Clickable
	lastRefVersion     uint64

	// Toolbar, editor & console controls
	btnRun                widget.Clickable
	btnDebug              widget.Clickable
	btnStep               widget.Clickable
	btnNext               widget.Clickable
	btnStepOut            widget.Clickable
	btnRunToCursor        widget.Clickable
	btnContinue           widget.Clickable
	toolTip               toolTip
	btnToSyscall          widget.Clickable
	btnToCall             widget.Clickable
	btnInterrupt          widget.Clickable
	btnStop               widget.Clickable
	asmMenu               components.Dropdown
	btnSyntax             widget.Clickable
	btnSettings           widget.Clickable
	btnToggleInspector    widget.Clickable
	btnSave               widget.Clickable
	btnClearCov           widget.Clickable
	btnToggleInlays       widget.Clickable
	btnClearLogs          widget.Clickable
	btnConsoleMode        widget.Clickable
	gdbConsoleMode        bool
	consoleFilter         consoleFilter
	consoleCache          consoleFilterCache
	btnFilterAll          widget.Clickable
	btnFilterIO           widget.Clickable
	btnFilterDebug        widget.Clickable
	btnFilterErrors       widget.Clickable
	btnConsoleInputToggle widget.Clickable
	consoleInputPinned    bool
	focusConsoleInput     bool

	// Inspector controls
	activeInspectorTab inspectorTab
	tabsShown          inspectorTab // last active tab the strip scrolled to
	tabsWidth          int          // width of the strip then
	inspectorTabs      layout.List
	btnTabsLeft        widget.Clickable
	btnTabsRight       widget.Clickable
	tabsHiddenLeft     bool // the strip has tabs before the ones in view
	tabsHiddenRight    bool // and after them
	btnTraceFormat     widget.Clickable
	btnRegCopy         widget.Clickable
	btnTabStack        widget.Clickable
	btnTabMemory       widget.Clickable
	btnTabSIMD         widget.Clickable
	btnTabWatch        widget.Clickable
	btnTabMore         widget.Clickable
	inspectorMoreMenu  components.ContextMenu
	inspectorLabels    inspectorTabLabels
	btnRecord          widget.Clickable
	btnRevStep         widget.Clickable
	btnRevNext         widget.Clickable
	btnRevCont         widget.Clickable
	btnHistPrev        widget.Clickable
	btnHistNext        widget.Clickable
	btnHistLive        widget.Clickable
	btnHistBannerLive  widget.Clickable
	btnSubCopy         widget.Clickable

	// Trace inspector controls. traceDoc and traceLine are the line chosen for
	// the next trace, until it is set; traceErr is why it was refused.
	traceCols     widget.Editor
	traceSkip     widget.Editor
	traceCond     widget.Editor
	btnTraceSet   widget.Clickable
	btnTraceClear widget.Clickable
	traceList     widget.List
	traceDoc      string
	traceLine     int // 1-based
	traceErr      string

	// Watch tab: the watched values, then the watchpoints, in one list
	watchList       widget.List
	values          valuePanel
	watchExprInput  widget.Editor
	watchWidth      int
	watchKind       debug.WatchKind
	btnWatchAdd     widget.Clickable
	btnWatchW1      widget.Clickable
	btnWatchW2      widget.Clickable
	btnWatchW4      widget.Clickable
	btnWatchW8      widget.Clickable
	btnWatchKW      widget.Clickable
	btnWatchKR      widget.Clickable
	btnWatchKA      widget.Clickable
	watchRemoveBtns []widget.Clickable

	// SIMD inspector controls
	btnSIMDFmt          widget.Clickable
	btnSIMDLanesPrev    widget.Clickable
	btnSIMDLanesNext    widget.Clickable
	simdList            widget.List
	simdLaneBtns        [][]widget.Clickable
	simdFirstLane       int
	simdCols            simdColCache
	simdEditReg         string
	simdEditLane        int
	simdEditInput       widget.Editor
	regValRows          []widget.Clickable
	regEditBtns         []widget.Clickable
	regCols             regColumns
	regSplit            regSplit
	regEditIdx          int
	regEditName         string
	regEditInput        widget.Editor
	flagBtns            [7]widget.Clickable
	showMinorFlags      bool
	btnToggleMinorFlags widget.Clickable
	stack               stackView
	guardText           guardBanner

	// Memory/Hex inspector controls
	memInput     widget.Editor
	memInputInit bool
	memWriteAddr widget.Editor
	memWriteHex  widget.Editor
	memWriteInit bool
	memCtl       widget.List // scrolls the rows of controls in a short pane
	memCtlFocus  event.Tag   // control last scrolled into view, nil in a tall pane
	btnMemWrite  widget.Clickable
	btnMemRSP    widget.Clickable
	btnMemRBP    widget.Clickable
	btnMemRIP    widget.Clickable
	btnMemRSI    widget.Clickable
	btnMemRDI    widget.Clickable
	btnMemG1     widget.Clickable
	btnMemG2     widget.Clickable
	btnMemG4     widget.Clickable
	btnMemG8     widget.Clickable
	btnMemASCII  widget.Clickable
	memList      widget.List

	// Disassembly tab of the main panel
	disasmOpen      bool          // the tab is in the strip
	disasmFront     bool          // that tab is in front of the source; implies disasmOpen
	disasmShown     disasmContent // what the last frame drew
	seenReveal      uint64        // the last Reveal.Seq seen, applied to the editor or not
	seenOpen        uint64        // the last Analysis.OpenSeq seen
	seenStep        lessonStep
	stripAction     components.TabActionKind // a click on that tab, for the next frame
	btnDisasmCopy   widget.Clickable
	btnDisasmSyntax widget.Clickable
	disasmList      widget.List
	lastDisasmRIP   uint64
	liveSel         uint64 // address of the selected live row, while liveSelOK
	liveSelOK       bool
	liveStop        liveStopKey // the stop liveSel was last reset for
	liveScroll      bool        // bring the selection into view on the next layout
	disasmRows      []widget.Clickable
	disasmBPRows    []widget.Clickable
	disasmAddrRows  []widget.Clickable
	disasmRunRows   []widget.Clickable
	disasmSetPCRows []widget.Clickable
	insnTokenCache  map[string][]lang.Token // by instruction text; see insnTokens

	// Static listing shown while no session is active (static_disasm.go).
	staticList      widget.List
	staticRows      []staticRow
	staticShownRows []int  // instructions laid out in the last frame
	staticFile      string // which file the listing shows
	staticSeq       uint64 // Analysis.Seq of the rows shown
	staticFollow    bool   // the next frame checks that the selection is in view
	staticNavSeq    uint64 // Analysis.NavSeq last scrolled to
	gotoInput       widget.Editor
	gotoErr         string
	btnContinueList widget.Clickable
	btnEarlierList  widget.Clickable
	btnDebugBinary  widget.Clickable
	binaryPrompt    binaryPrompt

	binaryView      binaryView
	cfg             cfgView // the Graph view (cfg_view.go)
	viewTabList     layout.List
	viewTabs        [viewCount]widget.Clickable
	binaryFilter    widget.Editor
	binaryArgs      widget.Editor // shows StateSnapshot.BinaryArgs
	binaryList      widget.List
	binaryRows      []staticRow     // clickables of the Symbols and Strings rows
	binaryShownRows []int           // list positions laid out in the last frame
	rowFilter       binaryRowFilter // the rows of the Symbols and Strings views
	binaryLines     []string        // the Overview
	binaryKey       binaryKey       // what binaryLines and the last search were made from
	binaryMsg       string          // why the last click went nowhere
	filterPasses    int             // times the above were rebuilt
	btnBinaryBack   widget.Clickable
	btnBinaryFwd    widget.Clickable
	btnCloseBinary  widget.Clickable
	btnOpenBinary   widget.Clickable
	binaryDock      binaryDock

	// consoleInput is the Console's stdin row for the running program.
	consoleInput widget.Editor

	// Shortcut table built by applyKeymap: the chord to command
	// lookup, the key filters, and the subset used while an explorer prompt
	// owns Ctrl+W and Ctrl+N as text keys.
	keymap     app.Keymap
	customKeys map[string]string // Config.Keybindings the keymap was built from
	// dispatchHook, when set by a test, receives each command a key routes to
	// instead of dispatch running it.
	dispatchHook func(app.CommandID)
	cmdByKey     map[shortcut]app.CommandID
	cmdFilters   []event.Filter

	// Panel focus (Milestone 6): region tags that take keyboard focus for the
	// Explorer, Registers, Stack/Memory/Disassembly and Console panels, and the
	// last panel known to hold focus.
	explorerFocus panelTag
	// pressedTag is the panel tag a pointer press last landed on, until
	// panelFrame hands the panel focus.
	pressedTag   event.Tag
	regFocus     panelTag
	subFocus     panelTag
	mainFocus    panelTag // the disassembly
	consoleFocus panelTag
	lastPanel    panelID

	// dimTh is th with header strips receded into the window background; panels
	// that do not hold focus lay out with it under dim_unfocused. Rebuilt in
	// syncTheme, never per frame.
	dimTh *uitheme.ResolvedTheme

	// Scrollable panel lists
	regList   widget.List
	stackList widget.List
	vmmapList widget.List
	// The Screen tab scrolls its lines with the first and its columns with the second.
	screenList, screenColumns widget.List
	machine                   machineView
	historyList               widget.List
	historyRows               []widget.Clickable
	consoleList               widget.List
	diagRows                  []widget.Clickable
}

// NewShell constructs a Shell connected to ctrl and fonts, initializing the
// Explorer sidebar, resizable splits, tab bar, and syntax-highlighted editor
// from ctrl's active document. If fonts is nil, a default FontRegistry backed
// by bundled Go fonts is created.
func NewShell(ctrl *app.Controller, fonts *uitheme.FontRegistry) *Shell {
	if fonts == nil {
		fonts = uitheme.NewFontRegistry()
	}

	snap := ctrl.Snapshot()
	th := uitheme.ResolveTheme(snap.Config, snap.Theme, fonts)
	bpGutter := NewBreakpointGutter(ctrl, th)
	diagGutter := NewDiagnosticGutter(th)
	covGutter := NewCoverageGutter(th)
	listingGutter := NewListingGutter()
	foldArrows := newFoldGutter(th)

	s := &Shell{
		textBuf:    make([]byte, textChunk),
		ctrl:       ctrl,
		fonts:      fonts,
		th:         th,
		brandIcon:  paint.NewImageOp(appicon.ToolbarImage()),
		cfgVersion: snap.ConfigVersion,
		knownFonts: len(fonts.Families()),
		explorer:   NewExplorerPanel(),
		// Without a session its registers are all zero.
		inspectorHidden: true,
		tabBar:          components.NewTabBar(),
		verticalSplit: &components.SplitPane{
			Axis:     layout.Vertical,
			Ratio:    0.78,
			MinRatio: 0.25,
			MaxRatio: 0.88,
		},
		explorerSplit: &components.SplitPane{
			Axis:     layout.Horizontal,
			Ratio:    0.16,
			MinRatio: 0.12,
			MaxRatio: 0.45,
		},
		editorSplit: &components.SplitPane{
			Axis:     layout.Horizontal,
			Ratio:    0.58,
			MinRatio: 0.25,
			MaxRatio: 0.85,
		},
		inspectorSplit: &components.SplitPane{
			Axis:     layout.Vertical,
			Ratio:    0.52,
			MinRatio: 0.25,
			MaxRatio: 0.78,
		},
		bpGutter:     bpGutter,
		diagGutter:   diagGutter,
		covGutter:    covGutter,
		lstGutter:    listingGutter,
		folds:        folding{gutter: foldArrows},
		settings:     NewSettingsModal(),
		palette:      NewCommandPalette(),
		bpDialog:     NewBreakpointDialog(),
		explain:      NewExplainDialog(),
		regCols:      newRegColumns(),
		regEditIdx:   -1,
		simdEditLane: -1,
		watchWidth:   8,
	}
	s.consoleFit.ratio = s.verticalSplit.Ratio
	s.explorerFit.ratio = s.explorerSplit.Ratio
	s.editorFit.ratio = s.editorSplit.Ratio
	s.tabEditor = s.newTabEditor()
	s.explorer.debugBody = s.layoutDebugSidebar
	s.workspaceSeq = snap.WorkspaceSeq
	s.lastPanel = panelEditor
	bpGutter.SetEditHandler(func(tabID string, line0 int) {
		opts, _ := ctrl.BreakpointAt(tabID, line0)
		s.bpDialog.Open(tabID, line0, opts)
	})
	s.settings.onImportTheme = func() { s.themeImport.Open(ctrl) }
	s.dimTh = dimmedTheme(th)
	s.regList.Axis = layout.Vertical
	s.stackList.Axis = layout.Vertical
	s.memList.Axis = layout.Vertical
	s.disasmList.Axis = layout.Vertical
	s.staticList.Axis = layout.Vertical
	s.simdList.Axis = layout.Vertical
	s.watchList.Axis = layout.Vertical
	s.vmmapList.Axis = layout.Vertical
	s.screenList.Axis = layout.Vertical
	s.historyList.Axis = layout.Vertical
	s.consoleList.Axis = layout.Vertical
	s.consoleInput.SingleLine = true
	s.gotoInput.SingleLine = true
	s.gotoInput.Submit = true
	s.binaryList.Axis = layout.Vertical
	s.binaryDock.list.Axis = layout.Vertical
	s.binaryDock.filter.SingleLine = true
	s.consoleInput.Submit = true
	s.regEditInput.SingleLine = true
	s.regEditInput.Submit = true
	s.simdEditInput.SingleLine = true
	s.simdEditInput.Submit = true
	s.traceList.Axis = layout.Vertical
	s.traceCols.SingleLine = true
	s.traceCols.Submit = true
	s.traceCond.SingleLine = true
	s.traceCond.Submit = true
	s.traceSkip.SingleLine = true
	s.traceSkip.Submit = true
	s.traceSkip.Filter = "0123456789"
	s.values.init()
	s.watchExprInput.SingleLine = true
	s.watchExprInput.Submit = true
	s.memWriteAddr.SingleLine = true
	s.memWriteAddr.Submit = true
	s.memWriteHex.SingleLine = true
	s.memWriteHex.Submit = true
	s.applyKeymap(snap.Config.KeymapPreset, snap.Config.Keybindings)

	s.applyEditorStyle(snap.Config)
	s.findBar = newFindBar()
	s.findBar.text = s.sourceText

	s.editor.SetText(snap.ActiveContent)
	s.applyIndent(snap.ActiveContent, snap.Config.Editor)
	s.loadedDocVersion, s.loadedTextVersion = snap.DocVersion, snap.TextVersion
	s.loadedTabID = snap.ActiveTabID
	s.bpGutter.SetTabID(s.loadedTabID)
	s.applyDiagnostics(snap)
	s.refreshSyntaxFlavor(snap.Assembler)
	s.rehighlight()
	s.restoreFolds()
	return s
}

// bindPaste ties a paste into ed to the tab that asked for it: the clipboard text
// arrives a frame after Ctrl+V, and another tab can be loaded by then. It
// replaces gvcode's own Ctrl+V command, which keeps no note of the asker.
func (s *Shell) bindPaste(ed *gvcode.Editor) {
	ed.RegisterCommand(s, key.Filter{Name: "V", Required: key.ModShortcut},
		func(gtx layout.Context, _ key.Event) gvcode.EditorEvent {
			if ed.Mode() != gvcode.ModeReadOnly {
				s.pasteTab = s.loadedTabID
				gtx.Execute(clipboard.ReadCmd{Tag: ed})
			}
			return nil
		})
	ed.WithOptions(gvcode.AddBeforePasteHook(func(text string) string {
		asked := s.pasteTab
		s.pasteTab = ""
		if asked != "" && asked != s.loadedTabID {
			s.ctrl.AppendLog("[ui] paste into " + asked + " was not applied: another tab is shown")
			return "" // gvcode inserts nothing and keeps the selection
		}
		return text
	}))
}

// Close releases background resources owned by Shell, canceling any in-flight
// native folder picker goroutine spawned by the Explorer panel.
func (s *Shell) Close() {
	s.rowFilter.close()
	s.binaryDock.rowFilter.close()
	if s.explorer != nil {
		s.explorer.Close()
	}
}

// SetSettingsOpen explicitly opens or closes the Settings modal overlay.
func (s *Shell) SetSettingsOpen(v bool) {
	s.settings.SetOpen(v)
}

// Layout draws the complete IDE window for the current frame, re-resolving
// theme/font snapshots whenever configuration or discovered system fonts change.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	snap, _ := s.refreshState()
	if snap.Analysis.Listing == nil { // nothing left of a closed binary
		s.staticFile, s.gotoErr = "", ""
	}
	s.syncGraphView(snap) // a debug session or a closed binary ends the graph
	s.keepDisasmFocus(gtx, snap)
	s.applyStripAction(gtx)
	if id := s.paletteChosen; id != "" {
		s.paletteChosen = ""
		s.runPaletteCommand(gtx, id)
		snap, _ = s.refreshState()
	}
	baseMetric := gtx.Metric
	gtx.Metric = uitheme.ScaleMetric(baseMetric, s.th.UIScale)
	s.bpGutter.SetActiveLine(snap.ActiveLine)

	s.dropLatePaste(gtx)

	// Closed, or behind another question: it starts on its default button again.
	if s.explain.shown != nil && (snap.Explain == nil || snap.Unsaved != nil || snap.BinaryConfirm != "" || s.explorerPromptOpen()) {
		s.explain = NewExplainDialog()
		s.focusEditor = true // once no dialog is left
	}

	wasModalOpen := s.modalOpen(snap)
	if s.focusEditor && !wasModalOpen {
		s.focusEditor = false
		s.pressedTag = nil // a click that asked for this must not move the focus back
		gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
	}

	// Drain editor edits BEFORE shortcuts and clicks so same-frame typing plus
	// Ctrl+S / Ctrl+N / Ctrl+W / Save / Run / Debug flushes to the loaded tab
	// before saving, building, or switching tabs. Edits name loadedTabID: a
	// debugger stop may have switched the active tab since the last paint.
	stale := false
	if !wasModalOpen {
		// A tab switched since the last paint is not loaded yet. Its text may
		// have been replaced meanwhile, and the editor's must not overwrite it.
		held := ""
		if snap.ActiveTabID != s.loadedTabID {
			text, open := s.ctrl.TabContent(s.loadedTabID)
			held, stale = text, open && gvcode.StripLineEnding(text) != s.sourceText()
		}
		edChanged := false
		for {
			evt, ok := s.editor.Update(gtx)
			if !ok {
				break
			}
			switch e := evt.(type) {
			case gvcode.ChangeEvent:
				text := s.sourceText()
				if stale {
					s.ctrl.AppendLog("[ui] keys typed in " + s.loadedTabID + " were not applied: its text was replaced")
				} else {
					s.ctrl.UpdateTabContent(s.loadedTabID, text)
				}
				s.restoreCaret(text)
				s.refreshSyntaxFlavor(snap.Assembler)
				s.rehighlight()
				s.clearHover()
				edChanged = true
			case gvcode.HoverEvent:
				s.handleHoverEvent(e, snap)
			case gvcode.SelectEvent:
				s.clearHover()
			}
		}
		if stale {
			s.rewriteText(held) // or a queued command would build the replaced text
		}
		if edChanged {
			snap, _ = s.refreshState()
			s.bpGutter.SetActiveLine(snap.ActiveLine)
			if snap.ActiveTabID == s.loadedTabID {
				s.followed.line1 = snap.ActiveLine // an edit moved it, not the debugger: do not scroll
			}
		}
	}

	if s.handleShortcuts(gtx, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	// Process active modal actions before rendering the workspace so theme,
	// scale, and close transitions reflect across the entire window on the
	// same frame.
	if s.themeImport.IsOpen() {
		if s.themeImport.handleActions(gtx, s.ctrl, snap, s.pickThemeFile) {
			s.closedThemeImport(gtx)
		}
	} else if s.settings.Open() && s.settings.handleActions(gtx, s.ctrl, s.fonts, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}
	if snap.Unsaved == nil {
		s.unsaved.focused = false
	} else if choice, ok := s.unsaved.choice(gtx, *snap.Unsaved); ok {
		saveAsID := snap.Unsaved.SaveAsTab
		saveAsTitle := tabTitleByID(snap, saveAsID)
		s.resolveUnsaved(choice)
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
		if choice == app.UnsavedSaveAs && saveAsID != "" {
			s.openSaveAs(snap, saveAsID, saveAsTitle)
			s.closedModal(gtx)
		}
	}

	if snap.BinaryConfirm == "" || snap.Unsaved != nil {
		s.binaryPrompt = binaryPrompt{} // the next question starts on Cancel
	} else if run, ok := s.binaryPrompt.choice(gtx); ok {
		if run {
			s.ctrl.DebugBinary(true)
		} else {
			s.ctrl.CancelDebugBinary()
		}
		s.focusEditor = true
		snap, _ = s.refreshState()
		gtx.Execute(op.InvalidateCmd{})
	}

	if s.explorerPromptOpen() {
		if snap.Unsaved != nil || snap.BinaryConfirm != "" {
			s.explorer.focusInput = true // again after the other question
		} else {
			s.explorer.updatePrompt(gtx, s.ctrl, snap)
			snap, _ = s.refreshState()
		}
	}

	bgGtx := gtx
	if wasModalOpen || s.modalOpen(snap) {
		bgGtx = gtx.Disabled()
	}

	if s.handleClicks(bgGtx, snap) {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}
	s.drainPaintedInput(bgGtx, snap.Assembler, stale)
	// The queued input is applied: the new tab can be loaded and painted.
	s.holdTab = false
	if snap.ActiveTabID != s.loadedTabID {
		snap, _ = s.refreshState()
		s.bpGutter.SetActiveLine(snap.ActiveLine)
	}

	// A zoom or Settings change above may have installed a new scale.
	gtx.Metric = uitheme.ScaleMetric(baseMetric, s.th.UIScale)
	s.bpGutter.syncStops(snap)
	modalOpen := s.modalOpen(snap)
	disableBg := wasModalOpen || modalOpen
	// Views and tabs also change while the window is laid out.
	defer func() {
		s.syncGraphView(snap)
		if shown := s.disasmContent(snap); shown != s.disasmShown {
			s.disasmShown = shown
			gtx.Execute(op.InvalidateCmd{}) // the next frame runs keepDisasmFocus
		}
		if s.focusEditor && !s.modalOpen(snap) {
			gtx.Execute(op.InvalidateCmd{}) // the next frame moves the focus
		}
		if s.holdTab && snap.ActiveTabID != s.loadedTabID {
			gtx.Execute(op.InvalidateCmd{}) // the next frame loads the new tab
		}
		if s.explorerPromptOpen() && !modalOpen {
			gtx.Execute(op.InvalidateCmd{}) // the next frame shows the dialog
		}
	}()
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if disableBg {
				gtx = gtx.Disabled()
			}
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}
			if gtx.Constraints.Max.Y > 0 && gtx.Constraints.Max.Y < math.MaxInt/2 {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			}
			p := s.th.Palette
			components.FillRect(gtx, p.Bg)

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutToolbar(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return s.layoutActivityRail(gtx, snap)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.VDivider(gtx, p.Border)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							dims := s.layoutWorkspace(gtx, snap)
							snap, _ = s.refreshState()
							return dims
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.HDivider(gtx, p.Border)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return s.layoutStatusBar(gtx, snap)
				}),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			if !modalOpen {
				return layout.Dimensions{}
			}
			if snap.Unsaved != nil {
				return s.unsaved.Layout(gtx, s.th, *snap.Unsaved)
			}
			if snap.BinaryConfirm != "" {
				return s.binaryPrompt.Layout(gtx, s.th, snap.BinaryConfirm)
			}
			if s.explorerPromptOpen() {
				return s.explorer.layoutPrompt(gtx, s.th, snap)
			}
			if s.themeImport.IsOpen() {
				return s.themeImport.Layout(gtx, s.th, snap)
			}
			if s.settings.Open() {
				return s.settings.Layout(gtx, s.ctrl, s.th, s.fonts, snap, s.refreshState)
			}
			if s.bpDialog.IsOpen() {
				dims := s.bpDialog.Layout(gtx, s.th, s.ctrl, snap)
				if !s.bpDialog.IsOpen() {
					s.focusEditor = true
					gtx.Execute(op.InvalidateCmd{})
				}
				return dims
			}
			if snap.Explain != nil {
				dims, answer := s.explain.Layout(gtx, s.th, s.ctrl, snap.Explain)
				s.copyText(gtx, "explanation", answer)
				return dims
			}
			if id, ok := s.palette.Layout(gtx, s.th, s.keymap); ok {
				// Run it next frame, once the editor is enabled and can take focus.
				s.palette.Close()
				s.paletteChosen = id
				gtx.Execute(op.InvalidateCmd{})
			}
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
	)
}

// modalOpen reports whether a dialog is over the window.
func (s *Shell) modalOpen(snap app.StateSnapshot) bool {
	return s.settings.Open() || s.themeImport.IsOpen() || snap.Unsaved != nil || snap.BinaryConfirm != "" || snap.Explain != nil || s.explorerPromptOpen() || s.palette.IsOpen() || s.bpDialog.IsOpen()
}

func (s *Shell) refreshState() (app.StateSnapshot, *uitheme.ResolvedTheme) {
	snap := s.ctrl.Snapshot()
	themeChanged := s.syncTheme(snap)
	docReloaded := s.syncDocument(snap)
	if themeChanged || docReloaded || snap.DiagVersion != s.diagVersion {
		s.applyDiagnostics(snap)
	}
	if themeChanged || docReloaded || s.shownTutorial(snap) != s.tutorialPtr || s.loadedTabID != s.tutorialDocID {
		s.applyTutorialHighlights(snap)
	}
	if snap.RefVersion != s.lastRefVersion {
		s.lastRefVersion = snap.RefVersion
		if snap.RefVersion > 0 {
			s.activeConsoleTab = consoleTabRefs
		}
	}
	if docReloaded && s.findBar != nil && s.findBar.Open() {
		s.findBar.Refresh(s.sourceText())
		s.applyFindDecorations()
	}
	s.syncLiveSelection(snap)
	s.syncMainTab(snap)
	return snap, s.th
}

// applyFindEdit stores a replacement the find bar made in the loaded tab.
func (s *Shell) applyFindEdit(gtx layout.Context, asm toolchain.Kind) {
	s.ctrl.UpdateTabContent(s.loadedTabID, s.sourceText())
	s.refreshSyntaxFlavor(asm)
	s.rehighlight()
	s.findBar.Refresh(s.sourceText())
	s.applyFindDecorations()
	gtx.Execute(op.InvalidateCmd{})
}

// drainPaintedInput acts on the input for the find bar, the gutters and the fold
// arrows before anything can load another tab. Layout reads them too late: the
// tab strip, laid out first, may have loaded one by then. When the text they were
// made at was replaced meanwhile, replacements and breakpoint clicks do nothing.
func (s *Shell) drainPaintedInput(gtx layout.Context, asm toolchain.Kind, stale bool) {
	if stale {
		s.findBar.stale = true
		s.bpGutter.SetTabID("")
		defer func() {
			s.findBar.stale = false
			s.bpGutter.SetTabID(s.loadedTabID)
		}()
	}
	s.findBar.Update(gtx, s.editor, func() { s.applyFindEdit(gtx, asm) })
	// gvcode hit-tests these clicks against the gutter it painted last.
	for gutters := s.editor.GutterManager(); ; {
		if _, ok := gutters.Update(gtx); !ok {
			break
		}
	}
	s.applyFoldClicks(gtx)
}

func (s *Shell) applyFindDecorations() {
	s.editor.ClearDecorations(findDecorationSource)
	s.appliedFindCfgVer = s.cfgVersion
	if s.findBar == nil {
		return
	}
	s.appliedFindVer = s.findBar.version
	if !s.findBar.Open() {
		return
	}
	if decs := s.findBar.Decorations(s.th.Palette); len(decs) > 0 {
		_ = s.editor.AddDecorations(decs...)
	}
}

func (s *Shell) applyDiagnostics(snap app.StateSnapshot) {
	s.editor.ClearDecorations(diagDecorationSource)
	if decs := diagnosticDecorations(s.sourceText(), snap.Diagnostics, s.loadedTabID, s.th.Palette); len(decs) > 0 {
		_ = s.editor.AddDecorations(decs...)
	}
	s.diagGutter.SetDiagnostics(snap.Diagnostics, s.loadedTabID)
	s.diagVersion = snap.DiagVersion
}

func (s *Shell) syncDocument(snap app.StateSnapshot) bool {
	if s.holdTab && snap.ActiveTabID != s.loadedTabID {
		return false
	}
	if snap.DocVersion != s.loadedDocVersion || snap.ActiveTabID != s.loadedTabID {
		s.saveFolds()
		s.showTab(snap)
		s.applyEditorStyle(snap.Config) // it may have changed while the editor was hidden
		// A new text keeps every mark, including those gvcode adds to a clicked
		// word. The new text gets its own below and in refreshState.
		s.editor.ClearDecorations("")
		s.loadedDocVersion, s.loadedTextVersion = snap.DocVersion, snap.TextVersion
		// With no tab open, typed text would belong to no document and be lost.
		s.editor.WithOptions(gvcode.ReadOnlyMode(s.loadedTabID == ""))
		s.bpGutter.SetTabID(s.loadedTabID)
		s.refreshSyntaxFlavor(snap.Assembler)
		s.rehighlight()
		s.restoreFolds()
		s.clearHover()
		s.updateCaretIntelligence() // the info bar is laid out before the text
		return true
	}
	if snap.TextVersion != s.loadedTextVersion {
		s.loadedTextVersion = snap.TextVersion
		if s.rewriteText(snap.ActiveContent) {
			s.applyIndent(snap.ActiveContent, snap.Config.Editor) // Tab goes on with the indent the text now has
			s.refreshSyntaxFlavor(snap.Assembler)
			s.rehighlight()
			s.clearHover()
			s.lastCaretText = ""
			return true
		}
	}
	if snap.Assembler != s.syntaxAsm {
		s.refreshSyntaxFlavor(snap.Assembler)
		s.rehighlight()
		s.lastCaretText = "" // look at what is at the caret again
	}
	return false
}

func (s *Shell) syncTheme(snap app.StateSnapshot) bool {
	fontCount := len(s.fonts.Families())
	if snap.ConfigVersion == s.cfgVersion && fontCount == s.knownFonts {
		return false
	}
	s.th = uitheme.ResolveTheme(snap.Config, snap.Theme, s.fonts)
	s.dimTh = dimmedTheme(s.th)
	if snap.Config.KeymapPreset != s.keymap.Preset || !maps.Equal(snap.Config.Keybindings, s.customKeys) {
		s.applyKeymap(snap.Config.KeymapPreset, snap.Config.Keybindings)
	}
	s.cfgVersion = snap.ConfigVersion
	s.knownFonts = fontCount
	s.bpGutter.SetTheme(s.th)
	s.diagGutter.SetTheme(s.th)
	s.covGutter.SetTheme(s.th)
	s.folds.gutter.th = s.th
	s.applyEditorStyle(snap.Config)
	s.rehighlight()
	return true
}

func (s *Shell) handleShortcuts(gtx layout.Context, snap app.StateSnapshot) bool {
	if s.settings.recordingKey() && snap.Unsaved == nil && snap.BinaryConfirm == "" {
		return s.settings.recordKey(gtx, s.ctrl)
	}

	filters := s.cmdFilters
	if s.explorerPromptOpen() {
		filters = []event.Filter{escapeFilter}
	}

	changed := false
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		if snap.Unsaved != nil {
			// Only Escape acts while the unsaved-changes prompt is open.
			if ke.Name == key.NameEscape {
				s.resolveUnsaved(app.UnsavedCancel)
				snap = s.ctrl.Snapshot()
				changed = true
			}
			continue
		}
		if snap.BinaryConfirm != "" {
			// As above: nothing but Escape acts while a program waits to run.
			if ke.Name == key.NameEscape {
				s.ctrl.CancelDebugBinary()
				s.focusEditor = true
				snap = s.ctrl.Snapshot()
				changed = true
				gtx.Execute(op.InvalidateCmd{})
			}
			continue
		}
		if s.explorerPromptOpen() {
			if ke.Name == key.NameEscape {
				s.explorer.ClosePrompt()
			}
			continue
		}
		if snap.Explain != nil {
			if ke.Name == key.NameEscape {
				s.ctrl.CloseExplain()
				s.closedModal(gtx)
				snap = s.ctrl.Snapshot()
				changed = true
			}
			continue
		}
		if ke.Name == key.NameEscape {
			// Escape is a contextual dismiss, not a command.
			switch {
			case s.bpDialog.IsOpen():
				s.bpDialog.Close()
				s.closedModal(gtx)
			case s.palette.IsOpen():
				s.palette.Close()
				s.closedModal(gtx)
			case s.themeImport.IsOpen():
				if !s.themeImport.dismissPopup() {
					s.themeImport.Close()
					s.closedThemeImport(gtx)
				}
			case s.settings.Open():
				if !s.settings.dismissPopup() {
					s.settings.SetOpen(false)
				}
			case s.explorer.CancelDrag():
			case s.explorer.menu.IsOpen():
				s.explorer.menu.Close()
			case s.inspectorMoreMenu.IsOpen():
				s.inspectorMoreMenu.Close()
			case s.asmMenu.IsOpen():
				s.asmMenu.Close()
			case s.findBar != nil && s.findBar.Open():
				s.findBar.Close()
				s.applyFindDecorations()
				gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
			case s.hoverActive || s.sigHelpActive:
				s.clearHover()
				s.sigHelpActive = false
				s.sigHelpDismissed = true
			case s.regEditIdx >= 0:
				s.regEditIdx = -1
				s.regEditName = ""
				gtx.Execute(key.FocusCmd{Tag: &s.regFocus})
			case gtx.Focused(&s.cfg.tag):
				s.escapeGraph(gtx, snap)
			case s.simdEditReg != "":
				s.simdEditReg = ""
				s.simdEditLane = -1
				gtx.Execute(key.FocusCmd{Tag: &s.subFocus})
			case s.values.editing.Expr != "" && s.values.focused(gtx):
				s.values.stopEditing()
				gtx.Execute(key.FocusCmd{Tag: &s.subFocus})
			case gtx.Focused(&s.consoleInput):
				gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
			case s.disasmFront && s.lastPanel == panelEditor && s.cfg.active:
				s.escapeGraph(gtx, snap)
			case s.disasmFront && s.lastPanel == panelEditor:
				s.showSource()
			default:
				gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
			}
			continue
		}
		id, ok := s.cmdByKey[shortcut{ke.Name, ke.Modifiers}]
		if ok && s.dispatchHook != nil {
			// Test seam: record the routed command without running it.
			s.dispatchHook(id)
			continue
		}
		if ok && s.runQueued(gtx, id, snap) {
			// The next key is meant for the tab this one may have brought up.
			snap, _ = s.refreshState()
			changed = true
		}
	}
	return changed
}

// runQueued dispatches a command the user gave. One that switches tabs itself
// lets the next refresh load the tab it brought up, for the keys that follow.
func (s *Shell) runQueued(gtx layout.Context, id app.CommandID, snap app.StateSnapshot) bool {
	front := s.ctrl.Snapshot().ActiveTabID
	changed := s.dispatch(gtx, id, snap)
	// Stepping or closing from the held tab can leave the active tab as it was.
	if id == app.CmdTabNext || id == app.CmdTabPrev || id == app.CmdTabClose || s.ctrl.Snapshot().ActiveTabID != front {
		s.holdTab = false
	}
	return changed
}

// closedModal returns focus to the editor's panel after the palette or a dialog
// closes. It asks again on the next frame: a graph in the main panel is disabled, and so
// cannot take focus, while the modal is still on screen.
func (s *Shell) closedModal(gtx layout.Context) {
	s.focusEditor = true
	gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
	gtx.Execute(op.InvalidateCmd{})
}

// closedThemeImport returns to Settings, whose theme list may have changed, or
// to the editor when the dialog was opened from the palette.
func (s *Shell) closedThemeImport(gtx layout.Context) {
	s.settings.themes = nil
	if s.settings.Open() {
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	s.closedModal(gtx)
}

// pickThemeFile asks for a theme file on behalf of an opening of the import dialog.
func (s *Shell) pickThemeFile(session uint64) {
	req := filedialog.Request{Mode: filedialog.OpenFile, Title: "Open VS Code Theme"}
	s.explorer.pickThen(s.ctrl, req, func(path string, err error) (func(), error) {
		return func() { s.themeImport.pickedFile(s.ctrl, session, path, err) }, nil
	})
}

// dimmedTheme returns a copy of th whose header strips use the window
// background, so panels without focus recede while their text keeps the
// contrast the built-in themes are tested for.
func dimmedTheme(th *uitheme.ResolvedTheme) *uitheme.ResolvedTheme {
	dim := *th
	dim.Palette.HeaderBg = dim.Palette.Bg
	return &dim
}

func (s *Shell) explorerPromptOpen() bool {
	return s.explorer != nil && s.explorer.promptOpen()
}

// dispatch runs command id against the controller and reports whether state
// changed. With Settings open only settings.toggle acts. gtx is needed for
// console.focus, the one command that moves UI focus.
func (s *Shell) dispatch(gtx layout.Context, id app.CommandID, snap app.StateSnapshot) bool {
	if (s.settings.Open() && id != app.CmdSettingsToggle) || (s.palette.IsOpen() && id != app.CmdPalette) || s.bpDialog.IsOpen() || s.themeImport.IsOpen() {
		return false
	}
	if s.disasmFront {
		if handled, changed := s.dispatchDisasm(gtx, id, snap); handled {
			return changed
		}
	}
	switch id {
	case app.CmdPalette:
		if s.palette.IsOpen() {
			s.palette.Close()
			s.closedModal(gtx)
		} else {
			s.palette.Open()
		}
		return false
	case app.CmdCycleAssembler:
		_, ok := s.ctrl.CycleAssembler()
		return ok
	case app.CmdToggleSyntax:
		s.ctrl.ToggleDisassemblyFlavor()
	case app.CmdCycleRegFormat:
		s.ctrl.CycleRegisterFormat()
	case app.CmdToggleZebra:
		s.ctrl.ToggleInspectorZebra()
	case app.CmdCopyRegisters:
		s.copyText(gtx, "registers", app.FormatRegistersText(snap.Debug, s.regCols.copyModes()...))
		return false
	case app.CmdCopySIMD:
		s.copyText(gtx, "SIMD registers", app.FormatSIMDText(snap.Debug.SIMD, snap.Debug.FPControl, snap.SIMDFormat))
		return false
	case app.CmdCycleSIMDFormat:
		s.simdEditReg = ""
		s.simdEditLane = -1
		s.ctrl.CycleSIMDFormat()
	case app.CmdCopyPanel:
		if s.disasmFront && s.lastPanel == panelEditor {
			s.copyDisasm(gtx, snap)
		} else {
			s.copyInspector(gtx, snap)
		}
		return false
	case app.CmdMemoryGrouping:
		s.ctrl.SetMemoryGroup(nextMemoryGroup(snap.MemoryGroup))
	case app.CmdMemoryASCII:
		s.ctrl.ToggleMemoryASCII()
	case app.CmdConsoleClear:
		s.ctrl.ClearLogs()
	case app.CmdConsoleGDBMode:
		s.gdbConsoleMode = !s.gdbConsoleMode
		if s.gdbConsoleMode {
			s.consoleInputPinned = true
		}
		return false
	case app.CmdOpenFolder:
		s.explorer.OpenFolder(s.ctrl, snap.WorkspaceRoot)
		return false
	case app.CmdOpenFile:
		s.explorer.OpenFile(s.ctrl, snap.WorkspaceRoot)
		return false
	case app.CmdCloseFolder:
		s.ctrl.CloseFolder()
	case app.CmdOpenBinary:
		s.focusDisasm(gtx, &s.mainFocus) // where the result shows
		s.explorer.BrowseBinary(s.ctrl, snap.WorkspaceRoot)
		return false
	case app.CmdCloseBinary:
		s.ctrl.CloseBinary()
	case app.CmdBinaryGoto:
		if staticDisasmShown(snap) && snap.Analysis.Listing != nil {
			s.gotoErr = ""
			s.gotoInput.SetCaret(s.gotoInput.Len(), 0) // typing replaces the old one
			s.focusDisasm(gtx, &s.gotoInput)
		}
		return false
	case app.CmdBinarySearch:
		if staticDisasmShown(snap) && snap.Analysis.Listing != nil {
			s.syncStaticListing(snap.Analysis) // or an unseen navigation would undo the switch
			s.showBinaryView(snap.Analysis, viewSearch)
			s.binaryFilter.SetCaret(s.binaryFilter.Len(), 0) // typing replaces the old one
			s.focusDisasm(gtx, &s.binaryFilter)
		}
		return false
	case app.CmdDebugBinary:
		s.ctrl.DebugBinary(false)
	case app.CmdBinaryGraph:
		if staticDisasmShown(snap) && snap.Analysis.Listing != nil {
			s.syncStaticListing(snap.Analysis) // or an unseen navigation would undo the switch
			s.showBinaryView(snap.Analysis, viewGraph)
			s.focusDisasm(gtx, &s.cfg.tag)
		}
		return false
	case app.CmdBinaryBack:
		if staticDisasmShown(snap) {
			s.ctrl.BinaryBack()
		}
	case app.CmdBinaryForward:
		if staticDisasmShown(snap) {
			s.ctrl.BinaryForward()
		}
	case app.CmdNewFile:
		s.explorer.OpenNewFilePrompt()
		return false
	case app.CmdRenameFile:
		s.explorer.RequestRename(s.ctrl, snap.WorkspaceRoot, s.shownTab(snap).RelPath)
		return false
	case app.CmdExplorerMenu:
		s.explorer.OpenMenu(gtx, snap)
		return false
	case app.CmdRefreshWorkspace:
		s.explorer.Refresh(s.ctrl, snap)
		return false
	case app.CmdTabNext, app.CmdTabPrev:
		if s.explorerPromptOpen() || len(snap.Tabs) == 0 {
			return false
		}
		step := 1
		if id == app.CmdTabPrev {
			step = -1
		}
		return s.cycleTab(gtx, snap, step)
	case app.CmdSettingsToggle:
		s.settings.Toggle()
	case app.CmdImportVSCodeTheme:
		s.themeImport.Open(s.ctrl)
	case app.CmdTutorialOpen:
		s.openLearn()
		return false
	case app.CmdTutorialNext, app.CmdTutorialPrev, app.CmdTutorialHint, app.CmdTutorialReset:
		s.runLessonCommand(id, snap)
	case app.CmdTutorialTrashOld:
		s.ctrl.TrashOldLessons()
	case app.CmdRun:
		s.ctrl.RunBuildAndExec(s.sourceText(), s.loadedTabID)
	case app.CmdRunTestcases:
		s.ctrl.RunTestcases(s.sourceText(), s.loadedTabID)
	case app.CmdSizeReport:
		s.ctrl.ShowSizeReport(s.sourceText(), s.loadedTabID)
	case app.CmdDebugContinue:
		switch snap.DebugState {
		case app.DebugIdle:
			s.ctrl.StartDebug(s.sourceText(), s.loadedTabID)
		case app.DebugStopped:
			s.ctrl.StepDebug("continue")
		default:
			return false
		}
	case app.CmdDebugStop:
		s.ctrl.StopDebug()
	case app.CmdDebugRestart:
		s.ctrl.RestartDebug(s.sourceText(), s.loadedTabID)
	case app.CmdDebugInterrupt:
		s.ctrl.InterruptDebug()
	case app.CmdToggleBreakpoint:
		line, _ := s.editor.CaretPos()
		s.ctrl.ToggleBreakpoint(s.loadedTabID, line)
	case app.CmdEditBreakpoint:
		if s.loadedTabID == "" {
			return false
		}
		line, _ := s.editor.CaretPos()
		opts, _ := s.ctrl.BreakpointAt(s.loadedTabID, line)
		s.bpDialog.Open(s.loadedTabID, line, opts)
		return false
	case app.CmdToggleBreakpointEnabled:
		line, _ := s.editor.CaretPos()
		s.ctrl.ToggleBreakpointEnabled(s.loadedTabID, line)
	case app.CmdStepOver:
		s.ctrl.StepDebug("ni")
	case app.CmdStepInto:
		s.ctrl.StepDebug("si")
	case app.CmdStepOut:
		s.ctrl.StepOutDebug()
	case app.CmdRunToCursor:
		line, _ := s.editor.CaretPos()
		s.ctrl.RunToCursor(s.loadedTabID, line)
	case app.CmdRunThroughLine:
		line, _ := s.editor.CaretPos()
		s.ctrl.RunThroughLine(s.sourceText(), s.loadedTabID, line)
	case app.CmdTraceLine:
		s.openTrace(gtx, snap)
		return false
	case app.CmdClearTrace:
		s.clearTrace()
	case app.CmdNewScratchpad:
		tplID := "gas-scratch"
		if snap.Assembler == toolchain.KindNASM {
			tplID = "nasm-scratch"
		}
		s.showSource()
		s.ctrl.NewScratchTab(tplID)
	case app.CmdSetNextInstruction:
		line0, _ := s.editor.CaretPos()
		s.ctrl.SetNextInstructionAtLine(s.loadedTabID, line0)
	case app.CmdToggleListing:
		s.ctrl.ToggleListing()
	case app.CmdToggleABICheck:
		s.ctrl.ToggleABICheck()
	case app.CmdToggleSyscallCatch:
		s.ctrl.ToggleSyscallCatch()
	case app.CmdContinueToSyscall:
		s.ctrl.ContinueUntilSyscall()
	case app.CmdContinueToCall:
		s.ctrl.ContinueUntilCall()
	case app.CmdClearCoverage:
		s.ctrl.ClearCoverage()
	case app.CmdFold, app.CmdUnfold, app.CmdFoldFunctions, app.CmdFoldOthers, app.CmdUnfoldAll, app.CmdToggleFocusMode:
		s.runFoldCommand(id, snap)
	case app.CmdToggleInlays:
		s.ctrl.ToggleHistoryInlays()
	case app.CmdToggleRecord:
		s.ctrl.ToggleRecording()
	case app.CmdRecordReplay:
		if snap.DebugState != app.DebugIdle {
			return false
		}
		s.ctrl.RecordAndReplay(s.sourceText(), s.loadedTabID)
	case app.CmdReverseStepInto:
		s.ctrl.ReverseStepDebug("rsi")
	case app.CmdReverseStepOver:
		s.ctrl.ReverseStepDebug("rni")
	case app.CmdReverseContinue:
		s.ctrl.ReverseStepDebug("rcontinue")
	case app.CmdHistoryBack:
		s.ctrl.HistoryStepBack()
	case app.CmdHistoryForward:
		s.ctrl.HistoryStepForward()
	case app.CmdHistoryLive:
		s.ctrl.HistoryReturnToLive()
	case app.CmdDiagNext:
		s.ctrl.NextDiagnostic(1)
	case app.CmdDiagPrev:
		s.ctrl.NextDiagnostic(-1)
	case app.CmdZoomIn, app.CmdZoomOut, app.CmdZoomReset:
		s.ctrl.UpdateConfigDeferred(func(c *config.Config) {
			switch id {
			case app.CmdZoomIn:
				c.Accessibility.UIScale = config.StepUIScale(c.Accessibility.UIScale, 1)
			case app.CmdZoomOut:
				c.Accessibility.UIScale = config.StepUIScale(c.Accessibility.UIScale, -1)
			default:
				c.Accessibility.UIScale = config.DefaultConfig().Accessibility.UIScale
			}
		})
	case app.CmdFocusNextPanel:
		s.focusPanel(gtx, s.stepPanel(snap, s.focusedPanel(gtx), 1))
		return false
	case app.CmdFocusPrevPanel:
		s.focusPanel(gtx, s.stepPanel(snap, s.focusedPanel(gtx), -1))
		return false
	case app.CmdFocusRegisters:
		s.inspectorHidden = false
		s.binaryDock.showCPU = true
		s.focusPanel(gtx, panelRegisters)
		return false
	case app.CmdFocusStack:
		s.showInspectorTab(inspectorTabStack)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusMemory:
		s.showInspectorTab(inspectorTabMemory)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusDisassembly:
		s.showDisasm()
		s.focusPanel(gtx, panelEditor)
		return false
	case app.CmdFocusSIMD:
		s.showInspectorTab(inspectorTabSIMD)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusWatchpoints:
		s.showInspectorTab(inspectorTabWatch)
		s.watchList.ScrollTo(watchpointFormRow(snap))
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusHistory:
		s.showInspectorTab(inspectorTabHistory)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusTrace:
		s.showInspectorTab(inspectorTabTrace)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusVMMap:
		s.showInspectorTab(inspectorTabVMMap)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdFocusScreen:
		s.showInspectorTab(inspectorTabScreen)
		s.focusPanel(gtx, panelInspector)
		return false
	case app.CmdConsoleFocus:
		s.consoleInputPinned = true
		s.activeConsoleTab = consoleTabLogs
		s.focusConsoleInput = true
		gtx.Execute(key.FocusCmd{Tag: &s.consoleInput})
		gtx.Execute(op.InvalidateCmd{})
		return false
	case app.CmdFileSave:
		s.saveShownTab(snap)
	case app.CmdFileSaveAs:
		if s.loadedTabID == "" {
			return false
		}
		tab := s.shownTab(snap)
		s.openSaveAs(snap, s.loadedTabID, cmp.Or(tab.RelPath, tab.Title))
	case app.CmdTabClose:
		if s.explorerPromptOpen() {
			return false
		}
		if s.disasmFront {
			s.closeDisasm()
			return false
		}
		// Refresh even when the close is held back, so the
		// unsaved-changes prompt opens on this frame.
		s.ctrl.CloseTab(s.loadedTabID)
	case app.CmdTabNew:
		if s.explorerPromptOpen() {
			return false
		}
		s.showSource()
		s.ctrl.NewScratchTab("")
	case app.CmdGotoDefinition:
		caret, _ := s.editor.Selection()
		return s.ctrl.GotoDefinition(s.loadedTabID, caret)
	case app.CmdUndoRename:
		if err := s.ctrl.UndoRename(); err != nil {
			s.ctrl.AppendLog("[rename] " + err.Error())
		}
		return true
	case app.CmdFormatDocument:
		s.ctrl.FormatDocument(s.loadedTabID)
		return true
	case app.CmdToggleComment:
		if s.loadedTabID == "" {
			return false
		}
		s.toggleComment()
		return true
	case app.CmdRenameSymbol:
		caret, _ := s.editor.Selection()
		name, ok := s.ctrl.SymbolAt(s.loadedTabID, caret)
		if !ok {
			s.ctrl.AppendLog("[rename] place the caret on a label, macro or constant")
			return false
		}
		s.explorer.OpenRenameSymbolPrompt(s.loadedTabID, caret, name)
		return false
	case app.CmdFindReferences:
		caret, _ := s.editor.Selection()
		s.ctrl.FindReferences(s.loadedTabID, caret)
		s.activeConsoleTab = consoleTabRefs
		return true
	case app.CmdExplain:
		start, end := s.editor.Selection()
		s.ctrl.PrepareExplain(s.loadedTabID, min(start, end), max(start, end))
		return true
	case app.CmdFind:
		seed := singleLineSelection(s.editor)
		s.findBar.OpenFind(seed)
		s.findBar.Refresh(s.sourceText())
		s.applyFindDecorations()
		return false
	case app.CmdReplace:
		seed := singleLineSelection(s.editor)
		s.findBar.OpenReplace(seed)
		s.findBar.Refresh(s.sourceText())
		s.applyFindDecorations()
		return false
	case app.CmdWorkspaceSearch:
		seed := ""
		if !s.disasmFront {
			seed = singleLineSelection(s.editor)
		}
		s.explorer.OpenSearch(seed)
		return false
	default:
		s.ctrl.AppendLog("[ui] no handler for command " + string(id))
		return false
	}
	return id != app.CmdSettingsToggle
}

// nextMemoryGroup steps the Memory byte grouping through 1, 2, 4, 8 and back.
func nextMemoryGroup(cur int) int {
	switch cur {
	case 1:
		return 2
	case 2:
		return 4
	case 4:
		return 8
	default:
		return 1
	}
}

// runPaletteCommand runs a command the user chose in the palette. Focus goes
// to the editor first so commands that move focus (focus.*, console.focus,
// edit.find, search.workspace) win over it.
func (s *Shell) runPaletteCommand(gtx layout.Context, id app.CommandID) {
	s.pressedTag = nil
	gtx.Execute(key.FocusCmd{Tag: s.panelTag(panelEditor)})
	if id != app.CmdPalette {
		s.runQueued(gtx, id, s.ctrl.Snapshot())
	}
	gtx.Execute(op.InvalidateCmd{})
}

// resolveUnsaved answers the unsaved-changes prompt, reporting a failed save
// in the Console and closing the window when a held quit was confirmed.
func (s *Shell) resolveUnsaved(choice app.UnsavedChoice) {
	quit, err := s.ctrl.ResolveUnsaved(choice)
	if err != nil {
		s.ctrl.AppendLog(fmt.Sprintf("[workspace] %v", err))
	}
	if quit && s.OnQuit != nil {
		s.OnQuit()
	}
}

// shownTab is the tab whose text the editor holds, or zero when it is not open.
// Commands act on it and not on the active tab, which a debugger stop can switch
// before the editor loads the new one.
func (s *Shell) shownTab(snap app.StateSnapshot) app.TabSummary {
	if idx := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == s.loadedTabID }); idx >= 0 {
		return snap.Tabs[idx]
	}
	return app.TabSummary{}
}

func tabTitleByID(snap app.StateSnapshot, id string) string {
	if idx := slices.IndexFunc(snap.Tabs, func(t app.TabSummary) bool { return t.ID == id }); idx >= 0 {
		return snap.Tabs[idx].Title
	}
	return ""
}

func singleLineSelection(ed *gvcode.Editor) string {
	if ed.SelectionLen() == 0 {
		return ""
	}
	sel := ed.SelectedText()
	if sel == "" || strings.ContainsRune(sel, '\n') {
		return ""
	}
	return sel
}

func (s *Shell) openSaveAs(snap app.StateSnapshot, id, suggested string) {
	if suggested == workspace.UntitledTitle {
		suggested = ""
	}
	if s.explorer != nil {
		s.explorer.SaveAs(s.ctrl, snap.WorkspaceRoot, id, suggested)
	}
}

func (s *Shell) saveShownTab(snap app.StateSnapshot) {
	if err := s.ctrl.SaveTab(s.loadedTabID); err != nil {
		if errors.Is(err, workspace.ErrScratchDocument) {
			s.openSaveAs(snap, s.loadedTabID, s.shownTab(snap).Title)
			return
		}
		s.ctrl.AppendLog(fmt.Sprintf("[workspace] save failed: %v", err))
	}
}

func (s *Shell) handleClicks(gtx layout.Context, snap app.StateSnapshot) bool {
	changed := false

	// Its press also asks for the panel to be focused, maybe only next frame. The
	// path field, shown when there is no file dialog, must win: run it as the
	// palette does, once that is known.
	if s.btnOpenBinary.Clicked(gtx) {
		s.paletteChosen = app.CmdOpenBinary
		gtx.Execute(op.InvalidateCmd{})
	}

	// Every other button that has a command runs it through dispatch, so a click
	// and the palette execute the same code.
	run := func(id app.CommandID) {
		if s.dispatch(gtx, id, s.ctrl.Snapshot()) {
			changed = true
		}
	}
	for _, c := range []struct {
		clicked bool
		id      app.CommandID
	}{
		{s.btnRun.Clicked(gtx), app.CmdRun},
		{s.btnCloseBinary.Clicked(gtx), app.CmdCloseBinary},
		{s.btnBinaryBack.Clicked(gtx), app.CmdBinaryBack},
		{s.btnBinaryFwd.Clicked(gtx), app.CmdBinaryForward},
		{s.btnDebug.Clicked(gtx) || s.btnContinue.Clicked(gtx), app.CmdDebugContinue},
		{s.btnStep.Clicked(gtx), app.CmdStepInto},
		{s.btnNext.Clicked(gtx), app.CmdStepOver},
		{s.btnStepOut.Clicked(gtx), app.CmdStepOut},
		{s.btnRunToCursor.Clicked(gtx), app.CmdRunToCursor},
		{s.btnToSyscall.Clicked(gtx), app.CmdContinueToSyscall},
		{s.btnToCall.Clicked(gtx), app.CmdContinueToCall},
		{s.btnInterrupt.Clicked(gtx), app.CmdDebugInterrupt},
		{s.btnStop.Clicked(gtx), app.CmdDebugStop},
		{s.btnSyntax.Clicked(gtx) || s.btnDisasmSyntax.Clicked(gtx), app.CmdToggleSyntax},
		{s.btnTraceFormat.Clicked(gtx), app.CmdCycleRegFormat},
		{s.btnRegCopy.Clicked(gtx), app.CmdCopyRegisters},
		{s.btnSIMDFmt.Clicked(gtx), app.CmdCycleSIMDFormat},
		{s.btnMemASCII.Clicked(gtx), app.CmdMemoryASCII},
		{s.btnConsoleMode.Clicked(gtx), app.CmdConsoleGDBMode},
		{s.btnClearLogs.Clicked(gtx), app.CmdConsoleClear},
		{s.btnSettings.Clicked(gtx), app.CmdSettingsToggle},
		{s.btnSave.Clicked(gtx), app.CmdFileSave},
		{s.btnClearCov.Clicked(gtx), app.CmdClearCoverage},
		{s.btnToggleInlays.Clicked(gtx), app.CmdToggleInlays},
		{s.btnRecord.Clicked(gtx), app.CmdToggleRecord},
		{s.btnRevStep.Clicked(gtx), app.CmdReverseStepInto},
		{s.btnRevNext.Clicked(gtx), app.CmdReverseStepOver},
		{s.btnRevCont.Clicked(gtx), app.CmdReverseContinue},
		{s.btnHistPrev.Clicked(gtx), app.CmdHistoryBack},
		{s.btnHistNext.Clicked(gtx), app.CmdHistoryForward},
		{s.btnHistLive.Clicked(gtx) || s.btnHistBannerLive.Clicked(gtx), app.CmdHistoryLive},
	} {
		if c.clicked {
			run(c.id)
		}
	}
	s.handleActivityRailClicks(gtx)
	if kind, ok := s.asmMenu.Update(gtx, func() []components.Option { return assemblerOptions(snap.AssemblerList) }, string(snap.Assembler)); ok {
		if s.ctrl.SetAssembler(toolchain.Kind(kind)) {
			changed = true
		}
	}
	if s.btnToggleInspector.Clicked(gtx) {
		s.inspectorHidden = !s.inspectorHidden
	}
	if s.btnToggleAnchors.Clicked(gtx) {
		s.showTutorialAnchors = !s.showTutorialAnchors
		s.concealingAnchors = s.wantConcealAnchors()
		s.rehighlight()
		changed = true
	}
	if s.btnTabStack.Clicked(gtx) {
		s.activeInspectorTab = inspectorTabStack
	}
	if s.btnTabMemory.Clicked(gtx) {
		s.activeInspectorTab = inspectorTabMemory
	}
	if s.btnTabSIMD.Clicked(gtx) {
		s.activeInspectorTab = inspectorTabSIMD
	}
	if s.btnTabWatch.Clicked(gtx) {
		s.activeInspectorTab = inspectorTabWatch
	}
	if s.binaryDock.btnToggleMode.Clicked(gtx) {
		s.binaryDock.showCPU = !s.binaryDock.showCPU
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.btnWatchW1.Clicked(gtx) {
		s.watchWidth = 1
	}
	if s.btnWatchW2.Clicked(gtx) {
		s.watchWidth = 2
	}
	if s.btnWatchW4.Clicked(gtx) {
		s.watchWidth = 4
	}
	if s.btnWatchW8.Clicked(gtx) {
		s.watchWidth = 8
	}
	if s.btnWatchKW.Clicked(gtx) {
		s.watchKind = debug.WatchWrite
	}
	if s.btnWatchKR.Clicked(gtx) {
		s.watchKind = debug.WatchRead
	}
	if s.btnWatchKA.Clicked(gtx) {
		s.watchKind = debug.WatchAccess
	}
	if s.btnWatchAdd.Clicked(gtx) {
		if expr := strings.TrimSpace(s.watchExprInput.Text()); expr != "" {
			s.ctrl.AddWatchpoint(expr, s.watchWidth, s.watchKind)
			s.watchExprInput.SetText("")
			changed = true
		}
	}
	if s.btnMemRSP.Clicked(gtx) {
		s.memInput.SetText("rsp")
		s.ctrl.JumpMemory("rsp")
	}
	if s.btnMemRBP.Clicked(gtx) {
		s.memInput.SetText("rbp")
		s.ctrl.JumpMemory("rbp")
	}
	if s.btnMemRIP.Clicked(gtx) {
		s.memInput.SetText("rip")
		s.ctrl.JumpMemory("rip")
	}
	if s.btnMemRSI.Clicked(gtx) {
		s.memInput.SetText("rsi")
		s.ctrl.JumpMemory("rsi")
	}
	if s.btnMemRDI.Clicked(gtx) {
		s.memInput.SetText("rdi")
		s.ctrl.JumpMemory("rdi")
	}
	if s.btnMemG1.Clicked(gtx) {
		s.ctrl.SetMemoryGroup(1)
	}
	if s.btnMemG2.Clicked(gtx) {
		s.ctrl.SetMemoryGroup(2)
	}
	if s.btnMemG4.Clicked(gtx) {
		s.ctrl.SetMemoryGroup(4)
	}
	if s.btnMemG8.Clicked(gtx) {
		s.ctrl.SetMemoryGroup(8)
	}
	snap = s.ctrl.Snapshot()
	for i := range s.flagBtns {
		if s.flagBtns[i].Clicked(gtx) && snap.DebugState == app.DebugStopped && i < len(snap.Debug.Flags) {
			s.ctrl.ToggleFlag(snap.Debug.Flags[i].Name)
			changed = true
		}
	}
	for i := range s.regEditBtns {
		if s.regEditBtns[i].Clicked(gtx) && snap.DebugState == app.DebugStopped && i < len(snap.Debug.Registers) {
			r := snap.Debug.Registers[i]
			if debug.IsWritableRegister(r.Name) {
				s.regEditIdx = i
				s.regEditName = r.Name
				s.regEditInput.SetText(fmt.Sprintf("0x%x", r.Value))
				gtx.Execute(key.FocusCmd{Tag: &s.regEditInput})
				changed = true
			}
		}
	}
	if s.btnMemWrite.Clicked(gtx) && snap.DebugState == app.DebugStopped {
		s.ctrl.WriteMemoryExpr(s.memWriteAddr.Text(), s.memWriteHex.Text())
		changed = true
	}
	for i := range s.regValRows {
		if s.regValRows[i].Clicked(gtx) && i < len(snap.Debug.Registers) {
			expr := fmt.Sprintf("0x%x", snap.Debug.Registers[i].Value)
			s.memInput.SetText(expr)
			s.ctrl.JumpMemory(expr)
			s.activeInspectorTab = inspectorTabMemory
			changed = true
		}
	}
	for _, row := range s.stack.rows {
		if row.guard != (debug.StackGuard{}) && s.stack.guards[row.nth].Clicked(gtx) && canGuard(snap) {
			s.ctrl.GuardSlot(row.guard)
			changed = true
		}
		if row.kind == rowSlot && s.stack.clicks[row.nth].Clicked(gtx) && len(snap.Debug.Stack) > 0 {
			expr := fmt.Sprintf("0x%x", row.value)
			s.memInput.SetText(expr)
			s.ctrl.JumpMemory(expr)
			s.activeInspectorTab = inspectorTabMemory
			changed = true
		}
	}
	// The copy buttons name their panel, wherever the focus is.
	if s.btnSubCopy.Clicked(gtx) {
		s.copyInspector(gtx, snap)
	}
	if s.btnDisasmCopy.Clicked(gtx) {
		s.copyDisasm(gtx, snap)
	}
	for i := range s.disasmRows {
		if s.disasmRows[i].Clicked(gtx) && i < len(snap.Debug.Disasm) {
			s.selectLive(snap.Debug.Disasm[i].Address)
			gtx.Execute(key.FocusCmd{Tag: &s.mainFocus}) // for the arrows
			changed = true
		}
	}
	for i := range s.disasmBPRows {
		if s.disasmBPRows[i].Clicked(gtx) && i < len(snap.Debug.Disasm) {
			s.selectLive(snap.Debug.Disasm[i].Address)
			s.ctrl.ToggleDisasmBreakpoint(snap.Debug.Disasm[i])
			changed = true
		}
	}
	for i := range s.disasmAddrRows {
		if s.disasmAddrRows[i].Clicked(gtx) && i < len(snap.Debug.Disasm) {
			s.selectLive(snap.Debug.Disasm[i].Address)
			expr := fmt.Sprintf("0x%x", snap.Debug.Disasm[i].Address)
			s.memInput.SetText(expr)
			s.ctrl.JumpMemory(expr)
			s.showInspectorTab(inspectorTabMemory)
			changed = true
		}
	}
	for i := range s.disasmRunRows {
		if s.disasmRunRows[i].Clicked(gtx) && i < len(snap.Debug.Disasm) {
			s.selectLive(snap.Debug.Disasm[i].Address)
			s.ctrl.RunToAddress(snap.Debug.Disasm[i].Address)
			changed = true
		}
	}
	for i := range s.disasmSetPCRows {
		if s.disasmSetPCRows[i].Clicked(gtx) && i < len(snap.Debug.Disasm) {
			s.selectLive(snap.Debug.Disasm[i].Address)
			s.ctrl.SetNextInstruction(snap.Debug.Disasm[i].Address)
			changed = true
		}
	}
	for i := range s.diagRows {
		if s.diagRows[i].Clicked(gtx) {
			s.ctrl.GotoDiagnostic(i)
			changed = true
		}
	}

	return changed
}

func (s *Shell) copyText(gtx layout.Context, label, text string) {
	copyText(gtx, s.ctrl, label, text)
}

// copyText puts text on the clipboard and says so in the Console.
func copyText(gtx layout.Context, ctrl *app.Controller, label, text string) {
	if text == "" {
		return
	}
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text",
		Data: io.NopCloser(strings.NewReader(text)),
	})
	ctrl.AppendLog("[copy] copied " + label + " to clipboard")
}

// Least default widths of the side panes. They grow slowly in a wide window,
// and a small or zoomed one caps them at a share of it.
const (
	inspectorWidth   unit.Dp = 420 // an address in HEX and DEC on one line
	explorerMinWidth unit.Dp = 192 // Files, Outline and Search on one line
	consoleMinHeight unit.Dp = 180 // two header lines, the input row and a few lines of log
)

// splitFit keeps a divider at its default place as the window changes, until
// the user or a lesson moves it.
type splitFit struct {
	ratio float32 // the last one set here
}

func (f *splitFit) fit(sp *components.SplitPane, ratio float32) {
	if sp.Ratio == f.ratio {
		sp.Ratio, f.ratio = ratio, ratio
	}
}

// afterExplorer does what the explorer asked for when it opened a file or closed
// a dialog, which it also does while the sidebar is closed.
func (s *Shell) afterExplorer() {
	if s.explorer.openedSource {
		s.explorer.openedSource = false
		s.showSource()
	}
	if s.explorer.closedPrompt {
		s.explorer.closedPrompt = false
		s.focusEditor = true
	}
}

// showInspectorTab brings tab on display, also when the inspector is closed or
// the Binary Context is in its place.
func (s *Shell) showInspectorTab(tab inspectorTab) {
	s.inspectorHidden = false
	s.binaryDock.showCPU = true
	s.activeInspectorTab = tab
}

func (s *Shell) layoutWorkspace(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	s.syncLearnLayout(snap)
	// The inspector opens when it gets something to show, and can be closed again.
	needed := snap.DebugState != app.DebugIdle || s.binaryContextAvailable(snap)
	if needed && !s.inspectorNeeded {
		s.inspectorHidden = false
	}
	s.inspectorNeeded = needed
	right := func(gtx layout.Context) layout.Dimensions {
		curSnap, _ := s.refreshState()
		mainPane := func(gtx layout.Context) layout.Dimensions {
			if s.disasmFront {
				return s.panelFrame(gtx, panelEditor, s.disasmScrollList(curSnap), func(gtx layout.Context) layout.Dimensions {
					return s.layoutMainDisasm(gtx, curSnap)
				})
			}
			return s.panelFrame(gtx, panelEditor, nil, func(gtx layout.Context) layout.Dimensions {
				return s.layoutEditorPane(gtx, curSnap)
			})
		}
		editorAndConsole := func(gtx layout.Context) layout.Dimensions {
			if height := float32(gtx.Constraints.Max.Y); height > 0 {
				console := min(max(float32(gtx.Dp(consoleMinHeight)), 0.22*height), 0.35*height)
				s.consoleFit.fit(s.verticalSplit, 1-console/height)
			}
			return s.verticalSplit.Layout(gtx, s.th, mainPane, s.layoutConsolePane)
		}
		if s.inspectorHidden {
			return editorAndConsole(gtx)
		}
		if width := float32(gtx.Constraints.Max.X); width > 0 {
			share := float32(0.41)
			if width < float32(gtx.Dp(700)) {
				share = 0.46 // less would wrap a 64-bit value
			}
			inspector := min(max(float32(gtx.Dp(inspectorWidth)), 0.3*width), share*width)
			s.editorFit.fit(s.editorSplit, 1-inspector/width)
		}
		beforeRatio := s.editorSplit.Ratio
		dims := s.editorSplit.Layout(gtx, s.th,
			editorAndConsole,
			func(gtx layout.Context) layout.Dimensions {
				return s.layoutInspectorPane(gtx, curSnap)
			},
		)
		if s.learnLayout.active && s.editorSplit.Ratio != beforeRatio {
			s.learnLayout.editorDragged = true
		}
		return dims
	}
	if s.sidebarHidden {
		s.explorer.sync(snap) // its Layout does not run
	}
	if s.explorer.wanted {
		s.explorer.wanted = false
		s.sidebarHidden = false
	}
	if s.sidebarHidden {
		s.afterExplorer()
		return right(gtx)
	}
	if width := float32(gtx.Constraints.Max.X); width > 0 {
		explorer := min(max(float32(gtx.Dp(explorerMinWidth)), 0.16*width), 0.2*width)
		s.explorerFit.fit(s.explorerSplit, explorer/width)
	}
	return s.explorerSplit.Layout(gtx, s.th,
		func(gtx layout.Context) layout.Dimensions {
			return s.panelFrame(gtx, panelExplorer, s.explorer.activeList(), func(gtx layout.Context) layout.Dimensions {
				dims := s.explorer.Layout(gtx, s.ctrl, s.th, snap)
				if s.explorer.closedMenu {
					s.explorer.closedMenu = false
					s.focusPanel(gtx, panelExplorer)
				}
				s.afterExplorer()
				return dims
			})
		},
		right,
	)
}

// fullWidth sets Min.X to Max.X when bounded so horizontal flex rows inside
// layout.Background span the full available width instead of collapsing.
func fullWidth(gtx layout.Context) layout.Context {
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < math.MaxInt/2 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	return gtx
}

// flexSpacer is a horizontal spacer for layout.Flexed(1, ...) that preserves
// its allocated minimum width so layout.Background never centers the row.
func flexSpacer(gtx layout.Context) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}
