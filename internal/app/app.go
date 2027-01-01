// Package app provides the headless IDE coordinator that owns mutex-guarded
// runtime state and orchestrates asynchronous build, execution, and debugging
// workflows.
//
// It intentionally contains zero UI or rendering imports (such as gioui.org or
// gvcode) and signals redraws exclusively through an injected invalidate
// callback so the coordinator remains 100% unit-testable without a display
// server.
package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

const (
	maxLogLines            = 400
	defaultBuildTimeout    = 10 * time.Second
	defaultDebugStartDelay = 10 * time.Second

	statusIdle = "idle"
	statusOk   = "ok"
	statusWarn = "warn"
	statusErr  = "err"
)

var errControllerClosed = errors.New("controller is closed")

// TabSummary is an immutable display summary of an open editor tab for UI rendering.
type TabSummary struct {
	ID       string
	Title    string
	RelPath  string
	Dirty    bool
	Scratch  bool
	IsEntry  bool
	Deleted  bool
	Conflict bool
}

// DebugState is the debug session lifecycle as the UI sees it. It decides
// which debug controls are offered, so repeated input in the wrong state is
// dropped rather than queued.
type DebugState uint8

// Debug session states.
const (
	DebugIdle     DebugState = iota // no session
	DebugStarting                   // building and launching; no stop yet
	DebugStopped                    // the target is paused and can be stepped
	DebugRunning                    // the target executes; only Interrupt and Stop apply
)

// SyscallInfo pairs a runtime syscall stop event with parameter names looked
// up from internal/lang's Linux x86-64 ABI table.
type SyscallInfo struct {
	debug.SyscallEvent
	ArgNames []string
}

// StateSnapshot is an immutable, deep-copied view of the coordinator's live
// state intended for race-free consumption by the UI frame loop.
type StateSnapshot struct {
	Config        config.Config
	ConfigVersion uint64 // increments whenever Config or Theme changes
	// Theme is the theme to draw with. It is the one before Config.Theme while the
	// file of a custom theme is read. Immutable.
	Theme              *config.ThemePalette
	Assembler          toolchain.Kind
	AssemblerList      []toolchain.Kind
	RegisterFormat     RegisterFormat
	SIMDFormat         debug.SIMDFormat
	ZebraRows          bool
	DisasmFlavor       string // "intel" or "att" (active override or session flavor)
	AddressBreakpoints []uint64
	// DisasmBreakpoints are the marks of Debug.Disasm by address, with the disabled
	// breakpoints that Debug.BreakpointAddrs leaves out. Nil when idle.
	DisasmBreakpoints map[uint64]BreakpointMark
	Watchpoints       []debug.Watchpoint
	WatchLimit        int
	SyscallCatch      bool
	LastSyscall       *SyscallInfo
	MemoryExpr        string             // default "rsp" (follows RSP on every stop)
	MemoryRegion      debug.MemoryRegion // latest bytes + per-byte Valid mask
	MemoryChanged     []bool             // parallel to MemoryRegion.Data: bytes that differ from the previous stop; nil when none do
	MemoryGroup       int                // 1, 2, 4, or 8 bytes per group
	MemoryASCII       bool               // show ASCII column
	MemoryError       string             // non-empty when MemoryExpr failed to resolve
	MemoryPending     bool               // a read newer than MemoryRegion / MemoryError is in flight
	Values            []ValueEntry       // the watched values, always of the live stop and never of HistoryCursor. Immutable.
	ValuesPending     bool               // a read newer than Values is in flight
	StopSeq           uint64             // +1 on every stop that is not a "refresh"
	// BinaryDebug reports that the debug session, starting or live, runs an
	// opened binary, named BinaryName.
	BinaryDebug bool
	BinaryName  string
	// BinaryConfirm is the path DebugBinary waits for the user to agree to run.
	// Answer with DebugBinary(true) or CancelDebugBinary.
	BinaryConfirm string
	// BinaryArgs is what SetBinaryArgs stored for Analysis.Path.
	BinaryArgs string
	// BinaryBreakpoints are the sorted file addresses of the breakpoints of
	// Analysis.Path. Immutable.
	BinaryBreakpoints []uint64
	// BinaryLoadBias is the runtime address minus the file address during a
	// binary session, for RunToAddress and SetNextInstruction. 0 until the
	// first stop.
	BinaryLoadBias uint64
	// BinaryPC is the file address of the current instruction of the shown stop.
	// It is valid only when BinaryPCInside: false when RIP is outside the
	// binary's segments (a library, the loader), when Analysis shows another
	// file, and outside a binary session.
	BinaryPC       uint64
	BinaryPCInside bool
	// BinaryUnlisted reports that the shown stop is inside the debugged binary,
	// but Analysis shows another file or another version of it.
	BinaryUnlisted bool
	ResumeError    string // why the last StepDebug or ContinueUntil command did not resume the program; "" when it did
	Busy           bool
	DebugState     DebugState
	DebugAvail     bool
	StatusKind     string // "idle", "ok", "warn", "err"
	StatusText     string
	BinarySize     int64
	ActiveLine     int   // the stop line while paused and the active tab holds the stop, else 0
	Breakpoints    []int // the active document's sorted 1-based line numbers
	Logs           []string
	LogVersion     uint64       // increments whenever Logs changes
	Diagnostics    []Diagnostic // last build's parsed diagnostics in tool order
	DiagVersion    uint64       // increments whenever Diagnostics is replaced
	Reveal         Reveal
	Debug          debug.Snapshot // the historical stop while HistoryCursor >= 0

	// Execution history (Milestone 8).
	RecordStatus    debug.RecordStatus // live recording state, even while browsing history
	History         []StopHistoryEntry // bounded stop ring, oldest first; entries are immutable
	HistoryCursor   int                // index into History being inspected read-only; -1 = live state
	HistoryInlays   map[int]string     // 1-based line -> inlay summary for the active tab
	ShowInlays      bool
	BreakpointOpts  map[int]BreakpointOptions // active document, 1-based line
	BreakpointCheck BreakpointCheck
	ABICheck        bool // config debug.abi_check: the System V ABI checker reports violations

	// ShowListing is the machine-code bytes toggle. Listing maps 1-based lines
	// of the active document to the bytes the last build's assembler emitted,
	// for the lines unchanged since; it is nil when the toggle is off or the
	// document was not built. ListingBytes is the most bytes a built line of the
	// document has, whatever was edited since. ListingOld means a text has
	// changed since the build, so the next build can give other bytes.
	ShowListing  bool
	Listing      map[int][]byte
	ListingBytes int
	ListingOld   bool

	// CoverageLines holds the active document's 1-based lines the debugger has
	// stopped on; CoverageCount is its size.
	CoverageLines map[int]bool
	CoverageCount int

	// ProgramRunning is true while a Run's binary executes or a run is being
	// recorded for replay; console input
	// and Interrupt then go to it.
	ProgramRunning bool
	// TestsRunning is true while Run Testcases builds and runs; StopDebug ends
	// it. Its programs have no terminal, so there is nothing to interrupt.
	TestsRunning bool
	// Tests holds the latest Run Testcases summary in this workspace, or nil
	// before the first run.
	Tests *TestRun
	// Trace is the trace table. Its Rows are shared, not copied: read-only.
	Trace TraceState
	// Tutorial holds the immutable catalog and active lesson state, or nil
	// until the embedded pack finishes loading.
	Tutorial *TutorialState

	WorkspaceRoot string
	WorkspaceSeq  uint64 // +1 whenever another set of documents replaces the open one, also from the same folder
	WorkspaceName string
	Project       workspace.ProjectConfig
	FileTree      *workspace.FileNode
	Tabs          []TabSummary
	ActiveTabID   string
	ActiveRelPath string
	ActiveContent string
	DocVersion    uint64
	// TextVersion changes when Format Document or Rename Symbol rewrote open tabs.
	// The documents are the same ones, so the editor can take it as an edit to
	// undo; after a new DocVersion it must load the text afresh.
	TextVersion uint64

	// Unsaved is non-nil while an action is held back because it would
	// discard unsaved edits; resolve it with Controller.ResolveUnsaved.
	Unsaved *UnsavedPrompt

	// Language intelligence & workspace search (Milestone 5).
	RefSymbol       string
	References      []lang.Reference
	RefVersion      uint64
	SearchQuery     string
	SearchResults   []lang.FileMatch
	SearchTruncated bool
	SearchBusy      bool
	SearchErr       string

	// Analysis is the binary of the static disassembly (Milestone 14).
	Analysis Analysis

	// ThemeImport is what the Import VS Code Theme dialog shows.
	ThemeImport ThemeImportState

	// Themes is what the Settings theme list offers.
	Themes ThemeList

	// Explain is the Explain with AI dialog, nil while it is closed. Immutable.
	Explain *ExplainState
	// AILock is what turned AI Explain off, such as "the AYRA_AI environment
	// variable", or "".
	AILock string
}

// Controller coordinates headless IDE runtime state, configuration updates,
// workspace/tab state, breakpoint management, and asynchronous build/run/debug
// goroutines.
//
// All public methods are safe for concurrent use. Call Close during shutdown
// to stop active debug sessions, wait for in-flight workers, and delete any
// remaining temporary build directories.
type Controller struct {
	cfgPath    string
	themesDir  string
	invalidate func()
	backends   map[toolchain.Kind]toolchain.Backend
	dbg        debug.Engine
	debugAvail bool
	trash      func(ctx context.Context, absPath string) error // workspace.Trash; tests replace it

	baseCtx context.Context
	cancel  context.CancelFunc

	// saveMu serializes disk writes from UpdateConfig so out-of-order saves
	// cannot clobber newer configuration changes without blocking Snapshot.
	saveMu sync.Mutex

	// sessionMu serializes disk writes from session persistence so out-of-order
	// saves cannot clobber newer tab/folder state without blocking Snapshot.
	sessionMu sync.Mutex

	// progressMu serializes disk writes from tutorial progress persistence.
	progressMu sync.Mutex

	mu            sync.Mutex
	closed        bool
	cfg           config.Config
	cfgVersion    uint64
	cfgSaveQueued bool
	assemblerList []toolchain.Kind
	assemblerIdx  int
	regFormat     RegisterFormat
	simdFormat    debug.SIMDFormat
	zebraRows     bool
	disasmFlavor  string
	// analysisSyntax is the static listing syntax chosen while idle or in a
	// binary session; unlike disasmFlavor it survives a debug session.
	analysisSyntax string
	an             analysisState
	memExpr        string
	memRegion      debug.MemoryRegion
	memSeen        debug.MemoryRegion // last region read while stopped, with the memBelowLen bytes below it
	memPrev        debug.MemoryRegion // memSeen as the current stop began
	memChanged     []bool             // memRegion against memPrev; replaced, never modified, so snapshots share it
	memGroup       int
	memASCII       bool
	memErr         string
	memSeq         uint64
	memDone        uint64 // memSeq of the last committed read
	memLen         int
	values         []ValueEntry                    // replaced, never modified, so snapshots share it
	valueSeen      map[workspace.SavedValue]string // texts last read while stopped
	valuePrev      map[workspace.SavedValue]string // valueSeen as the current stop began
	valueSeq       uint64
	valueDone      uint64 // valueSeq of the last committed read
	stopSeq        uint64
	resumeErr      string
	debugStdin     string // see SetDebugStdin
	busy           bool
	debugState     DebugState
	statusKind     string
	statusText     string
	binarySize     int64
	activeLine     int
	stopDocID      string                               // document holding the last stop; "" when unmapped
	breakpoints    map[string]map[int]BreakpointOptions // document ID -> 1-based line -> options
	removedBPs     map[string][]removedBreakpoints      // document ID -> what its edits removed, oldest first
	addrBPs        map[uint64]struct{}                  // validated instruction-address breakpoints
	stopAddrBPs    map[uint64]struct{}                  // addrBPs snapshot at last EventStopped
	watchpoints    []debug.Watchpoint
	syscallCatch   bool
	syscallBusy    bool // a SetSyscallCatch call is in flight; further toggles are ignored
	lastSyscall    *SyscallInfo
	logs           []string
	logVersion     uint64
	diags          []Diagnostic
	diagVersion    uint64
	diagCursor     int // -1 when no diagnostic is selected
	reveal         Reveal
	debugGen       uint64
	debugSnap      debug.Snapshot
	debugBuild     *toolchain.BuildResult
	debugReplay    bool // the last debug start was an rr replay
	debugMachine   bool // the last debug start booted a machine
	recorded       recordedRun
	bin            binaryDebugState
	through        *throughTarget
	debugAnn       sessionAnnotations
	trace          TraceState
	traceSeq       uint32 // last TraceState.ID given out
	traceRun       bool   // the session was started for the trace: pass its entry stop
	// bpWant/bpSent and addrWant/addrSent track source and address breakpoint
	// edits that the debug session may not have yet (pending when want != sent);
	// see applyPending.
	bpWant, bpSent     uint64
	addrWant, addrSent uint64
	history            stopHistory
	coverage           coverageTracker
	historyCursor      int // -1 = live state, else the History index shown read-only
	showInlays         bool
	listing            *builtListing
	breakCheck         BreakpointCheck
	breakCheckSeq      uint64

	// The launched session's source mapping (see launchBreakpoints and
	// docForFile). Valid while debugBuild is non-nil.
	debugBuiltID   string
	debugBuiltPath string
	debugRoot      string
	sessionMoves   entryMoves // files moved since the session started
	// builtLines maps the lines of documents edited since the last debug start
	// to the lines that were built; see builtLineLocked.
	builtLines  map[string][]int  // document -> built line of each line, 0 for an added one
	closedTexts map[string]string // see closeTabLocked; only files closed since the last debug start
	bpSyncMu    sync.Mutex        // orders breakpoint updates sent to the engine
	guardMu     sync.Mutex        // makes finding a guard and adding or removing it one step; taken before watchSyncMu and mu
	watchSyncMu sync.Mutex        // makes reading the engine's watchpoint list and storing it one step; taken before mu

	// console is the terminal of the live Run or Debug session, where
	// console input goes. While runCancel is non-nil it belongs to the Run or
	// the recording under way (which ends it); otherwise to the debug session.
	console      *consoleSession
	runCancel    context.CancelFunc // cancels the executing Run or recording; nil otherwise
	buildCancel  context.CancelFunc // cancels a Run that is still building; nil otherwise
	testCancel   context.CancelFunc // cancels the executing Run Testcases; nil otherwise
	progLineOpen bool               // the last log line is an unfinished program line

	ws           *workspace.Manager
	sessionPath  string
	foldsUnsaved bool // folds changed since the session was last saved

	// The state file of the open folder; see saveBreakpoints.
	bpPath         string // "" when its breakpoints are not saved
	bpVersion      uint64 // +1 with every change of a breakpoint or its line
	bpSavedVersion uint64
	bpSaveQueued   bool
	bpSaveMu       sync.Mutex // orders reads and writes of the files; taken before mu
	// bpOnDisk is what this window last read or wrote of the file, the base that
	// its changes are told from. Another window may have written more.
	bpOnDisk workspace.FolderState

	docVersion   uint64
	textVersion  uint64
	wsGen        uint64
	wsSeq        uint64 // StateSnapshot.WorkspaceSeq
	lastRename   *renamed
	treeGen      uint64
	scratchLibc  map[string]bool
	watchingDisk bool

	pending *pendingAction // action held back by unsaved edits
	quitOK  bool           // the user already confirmed quitting

	// indexCache is guarded by indexMu instead of mu, so that nothing else waits
	// while an index is built. Do not take mu while holding indexMu.
	indexMu    sync.Mutex
	indexCache lang.IndexCache

	// Language intelligence & workspace search state.
	diskAsmFiles    map[string]string
	diskRelPaths    []string
	refSymbol       string
	references      []lang.Reference
	refVersion      uint64
	searchGen       uint64
	searchCancel    context.CancelFunc
	searchQuery     string
	searchResults   []lang.FileMatch
	searchMoves     entryMoves // made while a search runs, which knows the old paths
	searchTruncated bool
	searchBusy      bool
	searchErr       string

	// Tutorial engine state (Milestone 13).
	lessonsDir         string
	progressPath       string
	lessons            []tutorial.Lesson
	tutorialLoaded     bool
	tutorialLoadErr    bool
	progress           tutorial.Progress
	progressVer        uint64
	progressSaveQueued bool
	activeLesson       *tutorial.Lesson
	activeSyntax       string
	activeVariant      *tutorial.Variant
	tutBuilt           bool
	tutBuildOK         bool
	tutBuiltSource     string
	hintsRevealed      int
	pred               *predictionRuntime
	tests              *TestRun
	tutorialState      *TutorialState

	themeImport themeImport
	themeList   themeList
	activeTheme activeTheme

	// Explain with AI state.
	aiPolicy      ai.Policy
	explain       *ExplainState // replaced, never modified, so snapshots share it
	explainReq    explainRequest
	explainGen    uint64             // +1 whenever the dialog closes or restarts
	explainCancel context.CancelFunc // cancels the last request; nil before one

	wg sync.WaitGroup
}

// NewController constructs a Controller from the initial user configuration,
// persistence paths, registered toolchain backends, optional debugger engine,
// and UI invalidation callback.
//
// Unavailable or nil backends are ignored when building the active assembler
// list; if no backend is available, the normalized default assembler kind is
// kept as a fallback entry so status displays remain well-defined. A nil
// invalidate callback is treated as a no-op.
func NewController(
	cfg config.Config,
	cfgPath, themesDir string,
	backends []toolchain.Backend,
	dbg debug.Engine,
	invalidate func(),
) *Controller {
	normCfg := config.Normalize(cfg)

	backendMap := make(map[toolchain.Kind]toolchain.Backend, len(backends))
	var asmList []toolchain.Kind
	for _, b := range backends {
		if b == nil || !b.Available() {
			continue
		}
		k := b.Kind()
		if _, exists := backendMap[k]; exists {
			continue
		}
		backendMap[k] = b
		asmList = append(asmList, k)
	}
	if len(asmList) == 0 {
		asmList = []toolchain.Kind{toolchain.Kind(normCfg.Toolchain.DefaultAssembler)}
	}

	asmIdx := slices.Index(asmList, toolchain.Kind(normCfg.Toolchain.DefaultAssembler))
	if asmIdx < 0 {
		asmIdx = 0
	}

	debugAvail := dbg != nil && dbg.Available()
	baseCtx, cancel := context.WithCancel(context.Background())

	ws := workspace.NewManager()
	activeAsm := asmList[asmIdx]
	ws.NewScratch(defaultScratchTitle(activeAsm), toolchain.DefaultSource(activeAsm))

	c := &Controller{
		cfgPath:       cfgPath,
		themesDir:     themesDir,
		invalidate:    invalidate,
		backends:      backendMap,
		dbg:           dbg,
		debugAvail:    debugAvail,
		trash:         workspace.Trash,
		baseCtx:       baseCtx,
		cancel:        cancel,
		cfg:           normCfg,
		assemblerList: asmList,
		assemblerIdx:  asmIdx,
		zebraRows:     true,
		an:            analysisState{view: Analysis{Selected: -1}},
		themeList:     themeList{list: config.ListThemeInfo},
		// Read here, before there is a window, so that it opens in its colors.
		activeTheme:   activeTheme{theme: config.LoadTheme(normCfg.Theme, themesDir), load: config.LoadTheme},
		simdFormat:    debug.SIMDFmtF32,
		memExpr:       "rsp",
		memGroup:      1,
		memLen:        defaultMemoryReadLen,
		memASCII:      true,
		statusKind:    statusIdle,
		statusText:    "Ready",
		breakpoints:   make(map[string]map[int]BreakpointOptions),
		addrBPs:       make(map[uint64]struct{}),
		diagCursor:    -1,
		historyCursor: -1,
		showInlays:    true,
		ws:            ws,
		docVersion:    1,
		scratchLibc:   make(map[string]bool),
		logs: []string{
			"Ayra IDE — Linux x86-64",
			fmt.Sprintf("Detected assemblers: %v | Debugger available: %v", asmList, debugAvail),
		},
	}
	return c
}

// SetSessionPath configures the file path used to load and persist workspace
// session state (last opened folder and open tabs).
func (c *Controller) SetSessionPath(path string) {
	c.mu.Lock()
	c.sessionPath = strings.TrimSpace(path)
	c.mu.Unlock()
}

// ThemesDir returns the directory path used for loading custom JSON themes.
func (c *Controller) ThemesDir() string {
	return c.themesDir
}

// Snapshot returns a deep-copied snapshot of all runtime state so callers can
// render UI frames without holding locks or racing with background workers.
func (c *Controller) Snapshot() StateSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	project := c.ws.Project()
	docs := c.ws.Tabs()
	var tabs []TabSummary
	if len(docs) > 0 {
		tabs = make([]TabSummary, len(docs))
		for i, doc := range docs {
			tabs[i] = TabSummary{
				ID:       doc.ID,
				Title:    doc.Title,
				RelPath:  doc.RelPath,
				Dirty:    doc.Dirty,
				Scratch:  doc.Scratch,
				IsEntry:  !doc.Scratch && project.EntryFile != "" && doc.RelPath == project.EntryFile,
				Deleted:  doc.Deleted,
				Conflict: doc.Conflict,
			}
		}
	}

	var activeID, activeRel, activeContent string
	if active, ok := c.ws.Active(); ok {
		activeID = active.ID
		activeRel = active.RelPath
		activeContent = active.Content
	}
	var listing map[int][]byte
	var listingBytes int
	var listingOld bool
	if c.cfg.Editor.ShowMachineCode { // comparing the text costs time on every edit
		if listing = c.listing.linesOf(activeID, activeContent); listing != nil {
			listingBytes = c.listing.moved.longest
			listingOld = c.listing.old(activeID, docs, c.diskAsmFiles, c.closedTexts) ||
				c.listing.builtWithOther(c.currentAssemblerLocked(), project.IncludePaths, project.ExtraAsmFlags)
		}
	}
	activeLine := 0
	if c.debugState == DebugStopped && activeID != "" && activeID == c.stopDocID {
		activeLine = c.activeLine
	}

	disasmFlavor := c.disasmFlavor
	if disasmFlavor == "" {
		disasmFlavor = c.debugSnap.DisasmFlavor
	}
	memRegion := debug.MemoryRegion{
		Address: c.memRegion.Address,
		Data:    slices.Clone(c.memRegion.Data),
		Valid:   slices.Clone(c.memRegion.Valid),
	}
	debugSnap := cloneDebugSnapshot(c.debugSnap)
	disasmBreakpoints := c.disasmBreakpointsLocked(nil)
	debugSnap.BreakpointAddrs = enabledAddrs(disasmBreakpoints)
	historyCursor := -1
	var lastSyscall *SyscallInfo
	if c.historyCursor >= 0 && c.historyCursor < len(c.history.buf) {
		e := c.history.buf[c.historyCursor]
		debugSnap = cloneDebugSnapshot(e.Snapshot)
		disasmBreakpoints = c.disasmBreakpointsLocked(e.Snapshot.Disasm)
		debugSnap.BreakpointAddrs = enabledAddrs(disasmBreakpoints)
		historyCursor = c.historyCursor
		activeLine = 0
		if c.debugState == DebugStopped && activeID != "" && activeID == e.DocID {
			activeLine = e.Line
		}
		if debugSnap.Syscall != nil {
			info := enrichSyscall(*debugSnap.Syscall)
			lastSyscall = &info
		}
	} else if c.lastSyscall != nil {
		cp := *c.lastSyscall
		cp.ArgNames = slices.Clone(c.lastSyscall.ArgNames)
		lastSyscall = &cp
	}
	var binaryName string
	var bias, pc uint64
	var pcInside, unlisted bool
	if s := c.bin.session; s != nil {
		binaryName, bias = s.name, s.bias
		if file, inside := s.fileAddr(debugSnap.RIP); inside {
			if c.viewShowsSessionLocked() {
				pc, pcInside = file, true
			} else {
				unlisted = true
			}
		}
	}
	var historyInlays map[int]string
	if c.showInlays {
		historyInlays = c.history.inlaysForDoc(activeID)
	}
	return StateSnapshot{
		Config:             c.cfg.Clone(),
		ConfigVersion:      c.cfgVersion,
		Theme:              c.activeTheme.theme,
		Assembler:          c.currentAssemblerLocked(),
		AssemblerList:      slices.Clone(c.assemblerList),
		RegisterFormat:     c.regFormat,
		SIMDFormat:         c.simdFormat,
		ZebraRows:          c.zebraRows,
		DisasmFlavor:       disasmFlavor,
		AddressBreakpoints: slices.Sorted(maps.Keys(c.addrBPs)),
		DisasmBreakpoints:  disasmBreakpoints,
		BinaryDebug:        binaryName != "",
		BinaryName:         binaryName,
		BinaryConfirm:      c.bin.confirm,
		BinaryArgs:         c.bin.args[c.an.view.Path],
		BinaryBreakpoints:  c.bin.breakpoints[c.an.view.Path].addrs,
		BinaryLoadBias:     bias,
		BinaryPC:           pc,
		BinaryPCInside:     pcInside,
		BinaryUnlisted:     unlisted,
		Watchpoints:        slices.Clone(c.watchpoints),
		WatchLimit:         debug.MaxHardwareWatchpoints,
		SyscallCatch:       c.syscallCatch,
		LastSyscall:        lastSyscall,
		MemoryExpr:         c.memExpr,
		MemoryRegion:       memRegion,
		MemoryChanged:      c.memChanged,
		MemoryGroup:        c.memGroup,
		MemoryASCII:        c.memASCII,
		MemoryError:        c.memErr,
		MemoryPending:      c.debugState == DebugStopped && c.memDone != c.memSeq,
		Values:             c.values,
		ValuesPending:      c.debugState == DebugStopped && len(c.values) > 0 && c.valueDone != c.valueSeq,
		StopSeq:            c.stopSeq,
		ResumeError:        c.resumeErr,
		Busy:               c.busy,
		DebugState:         c.debugState,
		DebugAvail:         c.debugAvail,
		StatusKind:         c.statusKind,
		StatusText:         c.statusText,
		BinarySize:         c.binarySize,
		ActiveLine:         activeLine,
		Breakpoints:        slices.Sorted(maps.Keys(c.breakpoints[activeID])),
		Logs:               slices.Clone(c.logs),
		LogVersion:         c.logVersion,
		Diagnostics:        slices.Clone(c.diags),
		DiagVersion:        c.diagVersion,
		Reveal:             c.reveal,
		Debug:              debugSnap,
		RecordStatus:       c.debugSnap.Record,
		History:            c.history.entries(),
		HistoryCursor:      historyCursor,
		HistoryInlays:      historyInlays,
		ShowInlays:         c.showInlays,
		ABICheck:           c.cfg.Debug.ABICheck,
		ShowListing:        c.cfg.Editor.ShowMachineCode,
		Listing:            listing,
		ListingBytes:       listingBytes,
		ListingOld:         listingOld,
		BreakpointOpts:     maps.Clone(c.breakpoints[activeID]),
		BreakpointCheck:    c.breakCheck,
		CoverageLines:      c.coverage.lines(activeID),
		CoverageCount:      c.coverage.count(activeID),
		WorkspaceRoot:      c.ws.Root(),
		WorkspaceSeq:       c.wsSeq,
		WorkspaceName:      c.ws.Name(),
		Project:            project,
		FileTree:           c.ws.Tree(),
		Tabs:               tabs,
		ActiveTabID:        activeID,
		ActiveRelPath:      activeRel,
		ActiveContent:      activeContent,
		DocVersion:         c.docVersion,
		TextVersion:        c.textVersion,
		Unsaved:            c.unsavedPromptLocked(),

		ProgramRunning:  c.runCancel != nil,
		TestsRunning:    c.testCancel != nil,
		Tests:           c.tests,
		Trace:           c.trace.shared(),
		Tutorial:        c.tutorialState,
		RefSymbol:       c.refSymbol,
		References:      slices.Clone(c.references),
		RefVersion:      c.refVersion,
		SearchQuery:     c.searchQuery,
		SearchResults:   slices.Clone(c.searchResults),
		SearchTruncated: c.searchTruncated,
		SearchBusy:      c.searchBusy,
		SearchErr:       c.searchErr,
		Analysis:        c.an.view,
		ThemeImport:     c.themeImport.state,
		Themes:          c.themeList.state,
		Explain:         c.explain,
		AILock:          c.aiLockLocked(project),
	}
}

// UpdateConfig applies fn to a copy of the active configuration, normalizes
// the result, increments ConfigVersion, persists it atomically to cfgPath when
// configured, and signals a UI redraw. Save errors are logged without panicking.
//
// fn executes while holding the Controller's internal state lock and must not
// call back into Controller methods. Calls made after Close are ignored.
func (c *Controller) UpdateConfig(fn func(*config.Config)) {
	if fn == nil {
		return
	}

	c.saveMu.Lock()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.saveMu.Unlock()
		return
	}
	next := c.cfg.Clone()
	fn(&next)
	next = config.Normalize(next)
	c.cfg = next
	c.cfgVersion++
	c.loadThemeLocked()
	cfgPath := c.cfgPath
	c.mu.Unlock()

	var saveErr error
	if cfgPath != "" {
		saveErr = config.Save(cfgPath, next)
	}
	c.saveMu.Unlock()

	if saveErr != nil {
		c.AppendLog(fmt.Sprintf("[config] failed to save settings: %v", saveErr))
	}
	c.notify()
}

// UpdateConfigDeferred applies fn like UpdateConfig but writes config.json on
// a background goroutine, so key-repeat zoom never fsyncs on the frame loop.
// The goroutine saves the newest config, so overlapping calls cannot persist
// a stale one. The same restrictions on fn and on calls after Close apply.
func (c *Controller) UpdateConfigDeferred(fn func(*config.Config)) {
	if fn == nil {
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	next := c.cfg.Clone()
	fn(&next)
	c.cfg = config.Normalize(next)
	c.cfgVersion++
	c.loadThemeLocked()
	if c.cfgPath != "" && !c.cfgSaveQueued {
		c.cfgSaveQueued = true
		c.wg.Go(c.saveLatestConfig)
	}
	c.mu.Unlock()

	c.notify()
}

// saveLatestConfig persists the current configuration under saveMu, coalescing
// overlapping UpdateConfigDeferred calls until no newer version is pending.
func (c *Controller) saveLatestConfig() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	for {
		c.mu.Lock()
		cfg, path, ver := c.cfg, c.cfgPath, c.cfgVersion
		c.mu.Unlock()

		if err := config.Save(path, cfg); err != nil {
			c.AppendLog(fmt.Sprintf("[config] failed to save settings: %v", err))
		}

		c.mu.Lock()
		if c.cfgVersion == ver {
			c.cfgSaveQueued = false
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
	}
}

// AppendLog appends one or more lines to the console log buffer, capping the
// retained history at 400 lines, and triggers a redraw.
func (c *Controller) AppendLog(lines ...string) {
	if len(lines) == 0 {
		return
	}

	c.mu.Lock()
	c.appendLogLocked(lines...)
	c.mu.Unlock()

	c.notify()
}

func (c *Controller) appendLogLocked(lines ...string) {
	c.logs = append(c.logs, lines...)
	c.progLineOpen = false
	c.trimLogsLocked()
}

// trimLogsLocked ends every change of the log: it caps it at maxLogLines,
// dropping the oldest lines, and counts the change.
func (c *Controller) trimLogsLocked() {
	c.logVersion++
	if len(c.logs) > maxLogLines {
		keep := c.logs[len(c.logs)-maxLogLines:]
		trimmed := make([]string, maxLogLines)
		copy(trimmed, keep)
		c.logs = trimmed
	}
}

// ClearLogs empties the console log buffer and triggers a redraw.
func (c *Controller) ClearLogs() {
	c.mu.Lock()
	c.logs = nil
	c.logVersion++
	c.progLineOpen = false
	c.mu.Unlock()

	c.notify()
}

// Close cancels in-flight background operations, stops the debugger engine,
// waits for all worker goroutines and in-flight config/session saves to finish,
// and cleans up any remaining temporary build and analysis directories. Close
// is idempotent.
func (c *Controller) Close() {
	c.mu.Lock()
	foldsUnsaved := c.foldsUnsaved
	c.mu.Unlock()
	if foldsUnsaved {
		c.persistSession()
	}

	c.mu.Lock()
	wasClosed := c.closed
	c.closed = true
	c.debugGen++
	c.wsGen++
	dbg := c.dbg
	wasActive := c.debugState != DebugIdle || c.busy
	c.debugState = DebugIdle
	c.activeLine = 0
	c.stopDocID = ""
	c.debugSnap = debug.Snapshot{}
	c.mu.Unlock()

	// After closed is set, so that no later save puts the editor's lines back.
	c.saveBreakpoints()

	// Drain any in-flight UpdateConfig disk save before returning.
	c.saveMu.Lock()
	c.saveMu.Unlock() //nolint:staticcheck // SA2001: the empty section is the point; Lock blocks until the in-flight save releases saveMu.

	if !wasClosed {
		c.cancel()
	}
	if dbg != nil && (wasActive || !wasClosed) {
		dbg.Stop()
	}

	c.wg.Wait()

	// Drain any in-flight session disk save after workers finish.
	c.sessionMu.Lock()
	c.sessionMu.Unlock() //nolint:staticcheck // SA2001: the empty section is the point; Lock blocks until the in-flight session save releases sessionMu.

	// Drain any in-flight tutorial progress save after workers finish.
	c.progressMu.Lock()
	c.progressMu.Unlock() //nolint:staticcheck // SA2001: the empty section is the point; Lock blocks until the in-flight save releases progressMu.

	c.mu.Lock()
	br := c.debugBuild
	c.debugBuild = nil
	analysisDir := c.an.dir
	c.an.dir = ""
	c.mu.Unlock()

	if analysisDir != "" {
		_ = os.RemoveAll(analysisDir)
	}

	if br != nil {
		_ = br.Cleanup()
	}
}

func (c *Controller) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Controller) currentAssemblerLocked() toolchain.Kind {
	if len(c.assemblerList) == 0 {
		return toolchain.KindGAS
	}
	return c.assemblerList[c.assemblerIdx]
}

// refuseBusyLocked reports whether a new background operation has to be refused.
// Most operations end by themselves soon, but a program can wait for input
// forever, so the log then says how to end it.
func (c *Controller) refuseBusyLocked() bool {
	if c.runCancel != nil && !c.closed {
		c.appendLogLocked("[run] a program is still running: type the input it waits for, or press Stop")
	}
	return c.closed || c.busy
}

func (c *Controller) finishBusy() {
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) setStatus(kind, msg string) {
	c.mu.Lock()
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}

// Redraw asks for a new frame, for a UI goroutine that has a result to show.
func (c *Controller) Redraw() { c.notify() }

func (c *Controller) notify() {
	if c.invalidate != nil {
		c.invalidate()
	}
}

func splitPrefixedLines(text, prefix string) []string {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return nil
	}
	var out []string
	for ln := range strings.SplitSeq(trimmed, "\n") {
		out = append(out, prefix+ln)
	}
	return out
}
