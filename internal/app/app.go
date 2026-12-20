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
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/workspace"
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
	ID      string
	Title   string
	RelPath string
	Dirty   bool
	Scratch bool
	IsEntry bool
}

// StateSnapshot is an immutable, deep-copied view of the coordinator's live
// state intended for race-free consumption by the UI frame loop.
type StateSnapshot struct {
	Config        config.Config
	ConfigVersion uint64
	Assembler     toolchain.Kind
	AssemblerList []toolchain.Kind
	ShowDecimal   bool
	Busy          bool
	Debugging     bool
	DebugAvail    bool
	StatusKind    string // "idle", "ok", "warn", "err"
	StatusText    string
	BinarySize    int64
	ActiveLine    int
	Breakpoints   []int // sorted 1-based line numbers
	Logs          []string
	Debug         debug.Snapshot

	WorkspaceRoot string
	WorkspaceName string
	Project       workspace.ProjectConfig
	FileTree      *workspace.FileNode
	Tabs          []TabSummary
	ActiveTabID   string
	ActiveRelPath string
	ActiveContent string
	DocVersion    uint64

	// Unsaved is non-nil while an action is held back because it would
	// discard unsaved edits; resolve it with Controller.ResolveUnsaved.
	Unsaved *UnsavedPrompt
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

	baseCtx context.Context
	cancel  context.CancelFunc

	// saveMu serializes disk writes from UpdateConfig so out-of-order saves
	// cannot clobber newer configuration changes without blocking Snapshot.
	saveMu sync.Mutex

	// sessionMu serializes disk writes from session persistence so out-of-order
	// saves cannot clobber newer tab/folder state without blocking Snapshot.
	sessionMu sync.Mutex

	mu            sync.Mutex
	closed        bool
	cfg           config.Config
	cfgVersion    uint64
	assemblerList []toolchain.Kind
	assemblerIdx  int
	showDecimal   bool
	busy          bool
	debugging     bool
	statusKind    string
	statusText    string
	binarySize    int64
	activeLine    int
	breakpoints   map[int]struct{}
	logs          []string
	debugGen      uint64
	debugSnap     debug.Snapshot
	debugBuild    *toolchain.BuildResult

	ws          *workspace.Manager
	sessionPath string
	docVersion  uint64
	wsGen       uint64
	treeGen     uint64
	scratchLibc map[string]bool

	pending *pendingAction // action held back by unsaved edits
	quitOK  bool           // the user already confirmed quitting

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
		baseCtx:       baseCtx,
		cancel:        cancel,
		cfg:           normCfg,
		assemblerList: asmList,
		assemblerIdx:  asmIdx,
		statusKind:    statusIdle,
		statusText:    "Ready",
		breakpoints:   make(map[int]struct{}),
		ws:            ws,
		docVersion:    1,
		scratchLibc:   make(map[string]bool),
		logs: []string{
			"ASM-IDE — Linux x86-64",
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
				ID:      doc.ID,
				Title:   doc.Title,
				RelPath: doc.RelPath,
				Dirty:   doc.Dirty,
				Scratch: doc.Scratch,
				IsEntry: !doc.Scratch && project.EntryFile != "" && doc.RelPath == project.EntryFile,
			}
		}
	}

	var activeID, activeRel, activeContent string
	if active, ok := c.ws.Active(); ok {
		activeID = active.ID
		activeRel = active.RelPath
		activeContent = active.Content
	}

	return StateSnapshot{
		Config:        c.cfg.Clone(),
		ConfigVersion: c.cfgVersion,
		Assembler:     c.currentAssemblerLocked(),
		AssemblerList: slices.Clone(c.assemblerList),
		ShowDecimal:   c.showDecimal,
		Busy:          c.busy,
		Debugging:     c.debugging,
		DebugAvail:    c.debugAvail,
		StatusKind:    c.statusKind,
		StatusText:    c.statusText,
		BinarySize:    c.binarySize,
		ActiveLine:    c.activeLine,
		Breakpoints:   slices.Sorted(maps.Keys(c.breakpoints)),
		Logs:          slices.Clone(c.logs),
		Debug:         cloneDebugSnapshot(c.debugSnap),
		WorkspaceRoot: c.ws.Root(),
		WorkspaceName: c.ws.Name(),
		Project:       project,
		FileTree:      c.ws.Tree(),
		Tabs:          tabs,
		ActiveTabID:   activeID,
		ActiveRelPath: activeRel,
		ActiveContent: activeContent,
		DocVersion:    c.docVersion,
		Unsaved:       c.unsavedPromptLocked(),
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

// AppendLog appends one or more lines to the console log buffer, capping the
// retained history at 400 lines, and triggers a redraw.
func (c *Controller) AppendLog(lines ...string) {
	if len(lines) == 0 {
		return
	}

	c.mu.Lock()
	c.logs = append(c.logs, lines...)
	if len(c.logs) > maxLogLines {
		keep := c.logs[len(c.logs)-maxLogLines:]
		trimmed := make([]string, maxLogLines)
		copy(trimmed, keep)
		c.logs = trimmed
	}
	c.mu.Unlock()

	c.notify()
}

// ClearLogs empties the console log buffer and triggers a redraw.
func (c *Controller) ClearLogs() {
	c.mu.Lock()
	c.logs = nil
	c.mu.Unlock()

	c.notify()
}

// ToggleRegisterDecimal switches register formatting between hexadecimal and
// decimal display modes and triggers a redraw.
func (c *Controller) ToggleRegisterDecimal() {
	c.mu.Lock()
	c.showDecimal = !c.showDecimal
	c.mu.Unlock()

	c.notify()
}

// ToggleBreakpoint toggles a breakpoint on 0-based editor line line0, storing
// it as a 1-based source line number for the debugger. Negative line numbers
// are ignored.
func (c *Controller) ToggleBreakpoint(line0 int) {
	if line0 < 0 {
		return
	}
	line1 := line0 + 1

	c.mu.Lock()
	if _, ok := c.breakpoints[line1]; ok {
		delete(c.breakpoints, line1)
	} else {
		c.breakpoints[line1] = struct{}{}
	}
	c.mu.Unlock()

	c.notify()
}

// HasBreakpoint reports whether a breakpoint is set on 0-based editor line line0.
func (c *Controller) HasBreakpoint(line0 int) bool {
	if line0 < 0 {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.breakpoints[line0+1]
	return ok
}

// CycleAssembler advances to the next available assembler backend, stopping
// any active debug session first. When the active tab is an unmodified scratch
// buffer, its title and content are updated to the new assembler's starter
// template and DocVersion is incremented; dirty scratch tabs and workspace
// files are left untouched. It returns the newly active assembler kind and
// true if the assembler changed, or the current kind and false when fewer than
// two assemblers are available or a background task is busy.
func (c *Controller) CycleAssembler() (toolchain.Kind, bool) {
	c.mu.Lock()
	if c.closed || c.busy || len(c.assemblerList) <= 1 {
		cur := c.currentAssemblerLocked()
		c.mu.Unlock()
		return cur, false
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.assemblerIdx = (c.assemblerIdx + 1) % len(c.assemblerList)
	next := c.assemblerList[c.assemblerIdx]
	if active, ok := c.ws.Active(); ok && active.Scratch && !active.Dirty {
		c.ws.CloseTab(active.ID)
		delete(c.scratchLibc, active.ID)
		c.ws.NewScratch(defaultScratchTitle(next), toolchain.DefaultSource(next))
		c.docVersion++
	}
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.AppendLog(fmt.Sprintf("Switched assembler to %s", strings.ToUpper(string(next))))
	return next, true
}

// OpenFolder asynchronously scans dir, loads any .asmide.json project config,
// switches to the project's assembler when available, opens the entry file (or
// first assembly file, falling back to a starter scratch tab), persists the
// session, and triggers a UI redraw. Blank paths or calls after Close are
// ignored.
//
// Opening a folder replaces every open tab, so when any tab has unsaved edits
// the folder is not opened; the request is held as Snapshot().Unsaved until
// ResolveUnsaved decides it.
func (c *Controller) OpenFolder(dir string) {
	c.openFolder(dir, false)
}

func (c *Controller) openFolder(dir string, force bool) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if !force && c.holdIfDirtyLocked(pendingAction{kind: pendingOpenFolder, arg: trimmed}) {
		c.mu.Unlock()
		c.notify()
		return
	}
	c.wsGen++
	gen := c.wsGen
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		c.loadFolderAsync(gen, trimmed, "", curAsm, asmList, force)
	})
	c.mu.Unlock()
}

// OpenPath asynchronously inspects path: directories are opened via folder
// scan, and regular files open their parent directory as the workspace while
// opening and focusing that file. Blank paths or calls after Close are ignored.
func (c *Controller) OpenPath(path string) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.wsGen++
	gen := c.wsGen
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		info, err := os.Stat(trimmed)
		if err != nil {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] failed to open path: %v", err))
			}
			return
		}
		if c.isWSGenStale(gen) {
			return
		}
		if info.IsDir() {
			c.loadFolderAsync(gen, trimmed, "", curAsm, asmList, false)
			return
		}
		if !info.Mode().IsRegular() {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] path %q is not a regular file or directory", trimmed))
			}
			return
		}
		absPath, err := filepath.Abs(filepath.Clean(trimmed))
		if err != nil {
			if c.setStatusIfWSGen(gen, statusErr, "Failed to open path") {
				c.AppendLog(fmt.Sprintf("[workspace] failed to resolve path: %v", err))
			}
			return
		}
		if resolved, evalErr := filepath.EvalSymlinks(absPath); evalErr == nil {
			absPath = resolved
		}
		c.loadFolderAsync(gen, filepath.Dir(absPath), filepath.Base(absPath), curAsm, asmList, false)
	})
	c.mu.Unlock()
}

// RestoreSession asynchronously reads the configured session file and reopens
// the previously active workspace folder and tabs. When no session path is set
// or the saved folder no longer exists, the initial scratch tab is left intact.
func (c *Controller) RestoreSession() {
	c.mu.Lock()
	if c.closed || c.sessionPath == "" {
		c.mu.Unlock()
		return
	}
	c.wsGen++
	gen := c.wsGen
	sessionPath := c.sessionPath
	curAsm := c.currentAssemblerLocked()
	asmList := slices.Clone(c.assemblerList)

	c.wg.Go(func() {
		state, loadWarnings, err := workspace.LoadSession(sessionPath)
		if c.isWSGenStale(gen) {
			return
		}
		for _, w := range loadWarnings {
			c.AppendLog("[workspace] " + w)
		}
		if err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] failed to load session: %v", err))
			return
		}
		if state.LastFolder == "" {
			return
		}

		scan, scanWarnings, err := workspace.ScanFolder(state.LastFolder)
		if c.isWSGenStale(gen) {
			return
		}
		if err != nil {
			c.AppendLog(fmt.Sprintf("[workspace] previous folder unavailable (%s): %v", state.LastFolder, err))
			return
		}

		targetAsm := resolveTargetAssembler(curAsm, asmList, scan.Project.Assembler)
		mgr := workspace.NewManager()
		mgr.ApplyFolderScan(scan)

		tabWarnings := mgr.RestoreTabs(state.OpenTabs, state.ActiveTab)
		warnings := append(scanWarnings, tabWarnings...)
		if len(mgr.Tabs()) == 0 {
			warnings = append(warnings, openInitialWorkspaceTab(mgr, scan, "", targetAsm)...)
		}

		wsName := mgr.Name()
		c.mu.Lock()
		if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
			c.mu.Unlock()
			return
		}
		// Edits typed while the session was loading must not be dropped.
		if c.holdIfDirtyLocked(pendingAction{kind: pendingOpenFolder, arg: state.LastFolder}) {
			c.mu.Unlock()
			c.notify()
			return
		}
		wasDebugging, dbg, br := c.stopDebugLocked()
		c.ws = mgr
		clear(c.scratchLibc)
		if scan.Project.Assembler != "" {
			if idx := slices.Index(c.assemblerList, toolchain.Kind(scan.Project.Assembler)); idx >= 0 {
				c.assemblerIdx = idx
			}
		}
		c.treeGen++
		c.docVersion++
		c.mu.Unlock()

		if wasDebugging && dbg != nil {
			dbg.Stop()
		}
		if br != nil {
			_ = br.Cleanup()
		}

		logLines := make([]string, 0, 1+len(warnings))
		logLines = append(logLines, fmt.Sprintf("[workspace] restored %s", wsName))
		for _, w := range warnings {
			logLines = append(logLines, "[workspace] "+w)
		}
		c.AppendLog(logLines...)
	})
	c.mu.Unlock()
}

// RefreshWorkspace asynchronously rescans the currently open workspace tree
// and reloads .asmide.json without replacing open tabs or bumping DocVersion.
// Calls made when no folder is open or after Close are ignored.
func (c *Controller) RefreshWorkspace() {
	c.mu.Lock()
	root := c.ws.Root()
	if c.closed || root == "" {
		c.mu.Unlock()
		return
	}
	gen := c.wsGen
	c.treeGen++
	treeGen := c.treeGen

	c.wg.Go(func() {
		tree, treeErr := workspace.ScanTree(root)
		proj, projWarnings, projErr := workspace.LoadProjectConfig(root)

		c.mu.Lock()
		if c.closed || c.wsGen != gen || c.treeGen != treeGen || c.ws.Root() != root || c.baseCtx.Err() != nil {
			c.mu.Unlock()
			return
		}
		if treeErr == nil {
			c.ws.SetTree(tree)
		}
		if projErr == nil {
			c.ws.SetProject(proj)
		}
		c.mu.Unlock()

		var logLines []string
		if treeErr != nil {
			logLines = append(logLines, fmt.Sprintf("[workspace] refresh tree failed: %v", treeErr))
		}
		if projErr != nil {
			logLines = append(logLines, fmt.Sprintf("[workspace] reload project config failed: %v", projErr))
		}
		for _, w := range projWarnings {
			logLines = append(logLines, "[workspace] "+w)
		}
		if len(logLines) > 0 {
			c.AppendLog(logLines...)
			return
		}
		c.notify()
	})
	c.mu.Unlock()
}

// OpenFile opens or focuses a workspace-relative file tab, increments
// DocVersion when the active tab changes, persists the session, and notifies
// the UI.
func (c *Controller) OpenFile(relPath string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	prevActive := c.ws.ActiveID()
	doc, err := c.ws.OpenFile(relPath)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	if doc.ID != prevActive {
		c.docVersion++
	}
	c.mu.Unlock()

	c.persistSession()
	c.notify()
	return nil
}

// SelectTab switches the active editor tab to id and reports whether the tab
// exists. When the active tab changes, DocVersion is incremented, session
// state is persisted, and a redraw is triggered.
func (c *Controller) SelectTab(id string) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	prevActive := c.ws.ActiveID()
	if !c.ws.SetActive(id) {
		c.mu.Unlock()
		return false
	}
	changed := prevActive != id
	if changed {
		c.docVersion++
	}
	c.mu.Unlock()

	if changed {
		c.persistSession()
		c.notify()
	}
	return true
}

// CloseTab closes tab id and reports whether it was closed. If closing removes
// the last open tab, a fresh default scratch tab is created so the editor
// always has an active buffer.
//
// A tab with unsaved edits is not closed: CloseTab returns false and the
// request is held as Snapshot().Unsaved until ResolveUnsaved decides it.
func (c *Controller) CloseTab(id string) bool {
	return c.closeTab(id, false)
}

func (c *Controller) closeTab(id string, force bool) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	if !force && c.holdIfDirtyLocked(pendingAction{kind: pendingCloseTab, arg: id}) {
		c.mu.Unlock()
		c.notify()
		return false
	}
	prevActive := c.ws.ActiveID()
	if !c.ws.CloseTab(id) {
		c.mu.Unlock()
		return false
	}
	delete(c.scratchLibc, id)
	if len(c.ws.Tabs()) == 0 {
		kind := c.currentAssemblerLocked()
		c.ws.NewScratch(defaultScratchTitle(kind), toolchain.DefaultSource(kind))
	}
	if c.ws.ActiveID() != prevActive {
		c.docVersion++
	}
	c.mu.Unlock()

	c.persistSession()
	c.notify()
	return true
}

// NewScratchTab creates and activates a new in-memory scratch tab initialized
// from templateID (falling back to the active assembler's starter program when
// templateID is empty or unrecognized). When the selected template targets an
// available assembler different from the active one, the active assembler is
// switched accordingly.
func (c *Controller) NewScratchTab(templateID string) workspace.Document {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return workspace.Document{}
	}

	var (
		title        string
		src          string
		linkLibc     bool
		wasDebugging bool
		dbg          debug.Engine
		br           *toolchain.BuildResult
	)
	if tpl, ok := toolchain.TemplateByID(strings.TrimSpace(templateID)); ok {
		title = cmp.Or(tpl.DefaultFile, defaultScratchTitle(tpl.Kind))
		src = tpl.Source
		linkLibc = tpl.LinkLibc
		if tpl.Kind != "" {
			_, wasDebugging, dbg, br = c.switchAssemblerLocked(tpl.Kind)
		}
	} else {
		kind := c.currentAssemblerLocked()
		title = defaultScratchTitle(kind)
		src = toolchain.DefaultSource(kind)
	}

	doc := c.ws.NewScratch(title, src)
	if linkLibc {
		c.scratchLibc[doc.ID] = true
	}
	c.docVersion++
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.notify()
	return doc
}

// CreateFile creates a new workspace file at relPath, optionally seeded with
// the built-in template matching templateID, activates its tab, bumps
// DocVersion, persists session state, and logs the creation.
func (c *Controller) CreateFile(relPath, templateID string) error {
	content := ""
	if id := strings.TrimSpace(templateID); id != "" {
		if tpl, ok := toolchain.TemplateByID(id); ok {
			content = tpl.Source
		}
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	doc, err := c.ws.CreateFile(relPath, content)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	c.persistSession()
	c.AppendLog(fmt.Sprintf("[workspace] created %s", doc.RelPath))
	return nil
}

// RenameFile renames a regular workspace file from oldRel to newRel, updates
// open tab metadata in place, bumps DocVersion, persists session state, and
// logs the rename.
func (c *Controller) RenameFile(oldRel, newRel string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	doc, err := c.ws.RenameFile(oldRel, newRel)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	c.persistSession()
	c.AppendLog(fmt.Sprintf("[workspace] renamed %s -> %s", strings.TrimSpace(oldRel), doc.RelPath))
	return nil
}

// SaveActiveTab atomically writes the active workspace tab to disk, clears its
// Dirty flag, and logs the save. Scratch tabs fail with
// workspace.ErrScratchDocument.
func (c *Controller) SaveActiveTab() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errControllerClosed
	}
	active, ok := c.ws.Active()
	if !ok {
		c.mu.Unlock()
		return workspace.ErrDocumentNotFound
	}
	if err := c.ws.SaveDocument(active.ID); err != nil {
		c.mu.Unlock()
		return err
	}
	relPath := active.RelPath
	c.mu.Unlock()

	c.AppendLog(fmt.Sprintf("[workspace] saved %s", relPath))
	return nil
}

// UpdateActiveContent records live editor edits for the active tab without
// incrementing DocVersion (so the editor does not reload or lose cursor
// position). A UI redraw is signaled only when the tab's Dirty state flips.
func (c *Controller) UpdateActiveContent(content string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	active, ok := c.ws.Active()
	if !ok {
		c.mu.Unlock()
		return
	}
	wasDirty := active.Dirty
	c.ws.UpdateContent(active.ID, content)
	updated, _ := c.ws.Active()
	dirtyFlipped := updated.Dirty != wasDirty
	c.mu.Unlock()

	if dirtyFlipped {
		c.notify()
	}
}

// RunBuildAndExec asynchronously assembles, links, and executes src using the
// active assembler backend. When src is empty, the active editor tab's content
// is used. Active workspace .asmide.json settings (include_paths, extra flags,
// link_libc, args, and workspace working directory) are forwarded to the build
// and execution; when the active tab is an .inc header and entry_file is
// configured, entry_file is built instead (using its open buffer if dirty).
// Any active debug session is stopped first, and the temporary BuildResult
// directory is always cleaned up when execution finishes. Calls made while
// another background operation is in progress or after Close are ignored.
func (c *Controller) RunBuildAndExec(src string) {
	c.mu.Lock()
	if c.closed || c.busy {
		c.mu.Unlock()
		return
	}
	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	runTimeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	wasDebugging := c.debugging
	dbg := c.dbg
	prevBuild := c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.statusKind = statusWarn
	c.statusText = "Building..."
	baseCtx := c.baseCtx
	req, runArgs, workDir := c.prepareBuildLocked(src)

	c.wg.Go(func() {
		defer c.finishBusy()

		if wasDebugging && dbg != nil {
			dbg.Stop()
		}
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}

		if backend == nil || !backend.Available() {
			c.setStatus(statusErr, fmt.Sprintf("Assembler %s unavailable", strings.ToUpper(string(kind))))
			c.AppendLog(fmt.Sprintf("[build] assembler %s is not available", kind))
			return
		}

		buildCtx, cancel := context.WithTimeout(baseCtx, defaultBuildTimeout)
		defer cancel()

		br, err := backend.Build(buildCtx, req)
		defer func() {
			if br != nil {
				_ = br.Cleanup()
			}
		}()

		if c.isClosed() {
			return
		}

		if err != nil {
			c.setStatus(statusErr, "Build failed")
			c.AppendLog("── BUILD ERROR ──")
			if br != nil && strings.TrimSpace(br.BuildLog) != "" {
				c.AppendLog(splitPrefixedLines(strings.TrimSpace(br.BuildLog), "")...)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.binarySize = br.BinarySize
		c.mu.Unlock()

		c.AppendLog(fmt.Sprintf(
			"── Built %s (%d bytes) in %v ──",
			strings.ToUpper(string(kind)),
			br.BinarySize,
			br.BuildTime.Round(time.Millisecond),
		))
		c.setStatus(statusWarn, "Running...")

		rr, err := toolchain.RunArgs(baseCtx, br.BinaryPath, runArgs, workDir, runTimeout)
		if c.isClosed() {
			return
		}
		if err != nil {
			c.setStatus(statusErr, "Run error")
			c.AppendLog("exec error: " + err.Error())
			return
		}

		if outLines := splitPrefixedLines(rr.Stdout, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}
		if errLines := splitPrefixedLines(rr.Stderr, "stderr │ "); len(errLines) > 0 {
			c.AppendLog(errLines...)
		}

		if rr.TimedOut {
			c.setStatus(statusErr, fmt.Sprintf("Timed out (%v)", runTimeout))
			c.AppendLog(fmt.Sprintf("[run] killed after %v timeout", runTimeout))
			return
		}

		c.setStatus(statusOk, fmt.Sprintf("Exited %d (%v)", rr.ExitCode, rr.Duration.Round(time.Microsecond)))
		c.AppendLog(fmt.Sprintf(
			"[run] exit code = %d (0x%X) in %v",
			rr.ExitCode,
			rr.ExitCode,
			rr.Duration.Round(time.Microsecond),
		))
	})
	c.mu.Unlock()

	c.notify()
}

// StartDebug asynchronously builds src and launches the configured debugger
// engine with the current breakpoint set. When src is empty, the active editor
// tab's content is used. Active workspace .asmide.json settings (include_paths,
// extra flags, link_libc, args, and workspace working directory) are forwarded
// to the build and debug LaunchSpec; when the active tab is an .inc header and
// entry_file is configured, entry_file is built instead (using its open buffer
// if dirty). The compiled BuildResult directory is retained while debugging
// and cleaned up when the target exits, on a subsequent build/debug start, on
// workspace/assembler switch, on StopDebug, or on Close.
func (c *Controller) StartDebug(src string) {
	c.mu.Lock()
	if c.closed || c.busy {
		c.mu.Unlock()
		return
	}
	if !c.debugAvail || c.dbg == nil {
		c.statusKind = statusErr
		c.statusText = "Debugger not available"
		c.mu.Unlock()
		c.AppendLog("[debug] debugger is not available")
		return
	}

	c.busy = true
	kind := c.currentAssemblerLocked()
	backend := c.backends[kind]
	bps := slices.Sorted(maps.Keys(c.breakpoints))
	wasDebugging := c.debugging
	dbg := c.dbg
	prevBuild := c.debugBuild
	c.debugGen++
	gen := c.debugGen
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.statusKind = statusWarn
	c.statusText = "Starting debugger..."
	baseCtx := c.baseCtx
	req, runArgs, workDir := c.prepareBuildLocked(src)

	c.wg.Go(func() {
		defer c.finishBusy()

		if wasDebugging {
			dbg.Stop()
		}
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}

		if backend == nil || !backend.Available() {
			c.setStatus(statusErr, fmt.Sprintf("Assembler %s unavailable", strings.ToUpper(string(kind))))
			c.AppendLog(fmt.Sprintf("[build] assembler %s is not available", kind))
			return
		}

		buildCtx, cancelBuild := context.WithTimeout(baseCtx, defaultBuildTimeout)
		defer cancelBuild()

		br, err := backend.Build(buildCtx, req)
		if err != nil {
			if br != nil {
				_ = br.Cleanup()
			}
			if c.isDebugGenStale(gen, false) {
				return
			}
			c.setStatus(statusErr, "Build failed")
			c.AppendLog("── BUILD ERROR ──")
			if br != nil && strings.TrimSpace(br.BuildLog) != "" {
				c.AppendLog(splitPrefixedLines(strings.TrimSpace(br.BuildLog), "")...)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}
		if c.isDebugGenStale(gen, false) {
			_ = br.Cleanup()
			return
		}

		startCtx, cancelStart := context.WithTimeout(baseCtx, defaultDebugStartDelay)
		defer cancelStart()

		snap, err := dbg.Start(startCtx, debug.LaunchSpec{
			BinaryPath:  br.BinaryPath,
			SourcePath:  br.SourcePath,
			Breakpoints: bps,
			Args:        runArgs,
			WorkDir:     workDir,
		})
		if err != nil {
			_ = br.Cleanup()
			if c.isDebugGenStale(gen, false) {
				return
			}
			c.setStatus(statusErr, "Debug start failed")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		c.mu.Lock()
		if c.closed || c.debugGen != gen {
			c.mu.Unlock()
			dbg.Stop()
			_ = br.Cleanup()
			return
		}
		c.binarySize = br.BinarySize
		c.debugSnap = cloneDebugSnapshot(snap)
		if snap.Exited {
			c.debugging = false
			c.activeLine = 0
			c.statusKind = statusOk
			c.statusText = fmt.Sprintf("Process exited (%d)", snap.ExitCode)
		} else {
			c.debugging = true
			c.activeLine = snap.Line
			c.debugBuild = br
			c.statusKind = statusWarn
			c.statusText = fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP)
		}
		c.mu.Unlock()

		if outLines := splitPrefixedLines(snap.TargetOut, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}

		if snap.Exited {
			dbg.Stop()
			_ = br.Cleanup()
			c.AppendLog(fmt.Sprintf("[debug] exited with code %d (0x%X)", snap.ExitCode, snap.ExitCode))
			return
		}
		c.AppendLog(fmt.Sprintf("[debug] paused at line %d (RIP=0x%016x)", snap.Line, snap.RIP))
	})
	c.mu.Unlock()

	c.notify()
}

// StepDebug asynchronously advances the active debug session according to
// action: "si" (single instruction), "ni" (next instruction over calls), or
// "continue" (resume until breakpoint or exit). Unknown actions or calls made
// when no session is active or another operation is busy are ignored.
func (c *Controller) StepDebug(action string) {
	if action != "si" && action != "ni" && action != "continue" {
		return
	}

	c.mu.Lock()
	if c.closed || c.busy || !c.debugging || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.busy = true
	dbg := c.dbg
	gen := c.debugGen

	c.wg.Go(func() {
		defer c.finishBusy()

		var (
			snap debug.Snapshot
			err  error
		)
		switch action {
		case "si":
			snap, err = dbg.StepInstruction()
		case "ni":
			snap, err = dbg.NextInstruction()
		case "continue":
			snap, err = dbg.Continue()
		}

		if err != nil {
			if c.isDebugGenStale(gen, true) {
				return
			}
			c.setStatus(statusErr, "Step error")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		var brToClean *toolchain.BuildResult
		c.mu.Lock()
		if c.closed || !c.debugging || c.debugGen != gen {
			c.mu.Unlock()
			return
		}
		c.debugSnap = cloneDebugSnapshot(snap)
		if snap.Exited {
			c.debugging = false
			c.activeLine = 0
			brToClean = c.debugBuild
			c.debugBuild = nil
			c.statusKind = statusOk
			c.statusText = fmt.Sprintf("Process exited (%d)", snap.ExitCode)
		} else {
			c.activeLine = snap.Line
			c.statusKind = statusWarn
			c.statusText = fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP)
		}
		c.mu.Unlock()

		if outLines := splitPrefixedLines(snap.TargetOut, "stdout │ "); len(outLines) > 0 {
			c.AppendLog(outLines...)
		}

		if snap.Exited {
			dbg.Stop()
			if brToClean != nil {
				_ = brToClean.Cleanup()
			}
			c.AppendLog(fmt.Sprintf("[debug] exited with code %d (0x%X)", snap.ExitCode, snap.ExitCode))
		}
	})
	c.mu.Unlock()

	c.notify()
}

// StopDebug terminates any active debug session, clears debugger state,
// removes its tracked build directory, and signals a redraw.
func (c *Controller) StopDebug() {
	c.mu.Lock()
	wasDebugging := c.debugging
	dbg := c.dbg
	br := c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	c.statusKind = statusIdle
	c.statusText = "Debug stopped"
	c.mu.Unlock()

	if dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}
	if wasDebugging {
		c.AppendLog("[debug] session stopped")
		return
	}
	c.notify()
}

// Close cancels in-flight background operations, stops the debugger engine,
// waits for all worker goroutines and in-flight config/session saves to finish,
// and cleans up any remaining temporary build directory. Close is idempotent.
func (c *Controller) Close() {
	c.mu.Lock()
	wasClosed := c.closed
	c.closed = true
	c.debugGen++
	c.wsGen++
	dbg := c.dbg
	wasActive := c.debugging || c.busy
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.mu.Unlock()

	// Drain any in-flight UpdateConfig disk save before returning.
	c.saveMu.Lock()
	c.saveMu.Unlock()

	if !wasClosed {
		c.cancel()
	}
	if dbg != nil && (wasActive || !wasClosed) {
		dbg.Stop()
	}

	c.wg.Wait()

	// Drain any in-flight session disk save after workers finish.
	c.sessionMu.Lock()
	c.sessionMu.Unlock()

	c.mu.Lock()
	br := c.debugBuild
	c.debugBuild = nil
	c.mu.Unlock()

	if br != nil {
		_ = br.Cleanup()
	}
}

// loadFolderAsync scans dir and swaps it in as the workspace. Unless force is
// set, the swap is held as an UnsavedPrompt when a tab became dirty while the
// scan was running, since replacing the workspace drops every open tab.
func (c *Controller) loadFolderAsync(gen uint64, dir, focusRel string, curAsm toolchain.Kind, asmList []toolchain.Kind, force bool) {
	scan, warnings, err := workspace.ScanFolder(dir)
	if err != nil {
		if c.setStatusIfWSGen(gen, statusErr, "Failed to open folder") {
			c.AppendLog(fmt.Sprintf("[workspace] failed to open folder: %v", err))
		}
		return
	}
	if c.isWSGenStale(gen) {
		return
	}

	targetAsm := resolveTargetAssembler(curAsm, asmList, scan.Project.Assembler)
	mgr := workspace.NewManager()
	mgr.ApplyFolderScan(scan)
	warnings = append(warnings, openInitialWorkspaceTab(mgr, scan, focusRel, targetAsm)...)

	wsName := mgr.Name()
	c.mu.Lock()
	if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
		c.mu.Unlock()
		return
	}
	if !force && c.holdIfDirtyLocked(pendingAction{kind: pendingOpenFolder, arg: dir}) {
		c.mu.Unlock()
		c.notify()
		return
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.ws = mgr
	clear(c.scratchLibc)
	if scan.Project.Assembler != "" {
		if idx := slices.Index(c.assemblerList, toolchain.Kind(scan.Project.Assembler)); idx >= 0 {
			c.assemblerIdx = idx
		}
	}
	if !c.busy && !c.debugging && c.statusKind == statusErr {
		c.statusKind = statusIdle
		c.statusText = "Ready"
	}
	c.treeGen++
	c.docVersion++
	c.mu.Unlock()

	if wasDebugging && dbg != nil {
		dbg.Stop()
	}
	if br != nil {
		_ = br.Cleanup()
	}

	c.persistSession()

	logLines := make([]string, 0, 1+len(warnings))
	logLines = append(logLines, fmt.Sprintf("[workspace] opened %s", wsName))
	for _, w := range warnings {
		logLines = append(logLines, "[workspace] "+w)
	}
	c.AppendLog(logLines...)
}

func (c *Controller) persistSession() {
	c.sessionMu.Lock()

	c.mu.Lock()
	if c.closed || c.sessionPath == "" {
		c.mu.Unlock()
		c.sessionMu.Unlock()
		return
	}
	path := c.sessionPath
	state := c.ws.SessionState()
	c.mu.Unlock()

	err := workspace.SaveSession(path, state)
	c.sessionMu.Unlock()

	if err != nil {
		c.AppendLog(fmt.Sprintf("[workspace] failed to save session: %v", err))
	}
}

func (c *Controller) prepareBuildLocked(src string) (toolchain.BuildRequest, []string, string) {
	root := c.ws.Root()
	proj := c.ws.Project()
	active, hasActive := c.ws.Active()

	var req toolchain.BuildRequest
	if root != "" {
		req.WorkDir = root
		req.IncludePaths = slices.Clone(proj.IncludePaths)
		req.ExtraAsm = slices.Clone(proj.ExtraAsmFlags)
		req.ExtraLink = slices.Clone(proj.ExtraLinkFlags)
		req.LinkLibc = proj.LinkLibc
	}

	effectiveSrc := src
	if effectiveSrc == "" && hasActive {
		effectiveSrc = active.Content
	}

	if hasActive && !active.Scratch {
		usedEntry := false
		if strings.EqualFold(filepath.Ext(active.RelPath), ".inc") && proj.EntryFile != "" && root != "" {
			if entryAbs, cleanEntry, err := workspace.SafeJoin(root, proj.EntryFile); err == nil {
				if entryDoc, open := c.ws.DocumentByID(cleanEntry); open && entryDoc.Dirty {
					req.Source = entryDoc.Content
					req.SourcePath = entryAbs
				} else {
					req.Source = ""
					req.SourcePath = entryAbs
				}
				usedEntry = true
			}
		}
		if !usedEntry {
			if !active.Dirty && effectiveSrc == active.Content {
				req.Source = ""
				req.SourcePath = active.AbsPath
			} else {
				req.Source = effectiveSrc
				req.SourcePath = active.AbsPath
			}
		}
	} else {
		req.Source = effectiveSrc
		req.LinkLibc = hasActive && c.scratchLibc[active.ID]
	}

	return req, slices.Clone(proj.Args), root
}

func (c *Controller) stopDebugLocked() (wasDebugging bool, dbg debug.Engine, br *toolchain.BuildResult) {
	wasDebugging = c.debugging
	dbg = c.dbg
	br = c.debugBuild
	c.debugGen++
	c.debugging = false
	c.activeLine = 0
	c.debugSnap = debug.Snapshot{}
	c.debugBuild = nil
	if wasDebugging {
		c.statusKind = statusIdle
		c.statusText = "Ready"
	}
	return wasDebugging, dbg, br
}

func (c *Controller) switchAssemblerLocked(kind toolchain.Kind) (bool, bool, debug.Engine, *toolchain.BuildResult) {
	idx := slices.Index(c.assemblerList, kind)
	if idx < 0 || idx == c.assemblerIdx {
		return false, false, nil, nil
	}
	wasDebugging, dbg, br := c.stopDebugLocked()
	c.assemblerIdx = idx
	return true, wasDebugging, dbg, br
}

func (c *Controller) setStatusIfWSGen(gen uint64, kind, msg string) bool {
	c.mu.Lock()
	if c.closed || c.wsGen != gen || c.baseCtx.Err() != nil {
		c.mu.Unlock()
		return false
	}
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
	return true
}

func (c *Controller) isWSGenStale(gen uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed || c.wsGen != gen || c.baseCtx.Err() != nil
}

func defaultScratchTitle(kind toolchain.Kind) string {
	if kind == toolchain.KindNASM {
		return "main.asm"
	}
	return "main.s"
}

func resolveTargetAssembler(cur toolchain.Kind, asmList []toolchain.Kind, projectAsm string) toolchain.Kind {
	if projectAsm != "" {
		candidate := toolchain.Kind(projectAsm)
		if slices.Contains(asmList, candidate) {
			return candidate
		}
	}
	return cur
}

func openInitialWorkspaceTab(mgr *workspace.Manager, scan workspace.FolderScan, focusRel string, targetAsm toolchain.Kind) []string {
	var warnings []string
	if focusRel != "" {
		if _, err := mgr.OpenFile(focusRel); err != nil {
			warnings = append(warnings, fmt.Sprintf("could not open %q: %v", focusRel, err))
		}
	} else if scan.Project.EntryFile != "" {
		if _, err := mgr.OpenFile(scan.Project.EntryFile); err != nil {
			warnings = append(warnings, fmt.Sprintf("could not open entry_file %q: %v", scan.Project.EntryFile, err))
		}
	}

	if len(mgr.Tabs()) == 0 {
		if first := firstAssemblyFile(scan.Tree); first != "" {
			if _, err := mgr.OpenFile(first); err != nil {
				warnings = append(warnings, fmt.Sprintf("could not open %q: %v", first, err))
			}
		}
	}

	if len(mgr.Tabs()) == 0 {
		mgr.NewScratch(defaultScratchTitle(targetAsm), toolchain.DefaultSource(targetAsm))
	}
	return warnings
}

func firstAssemblyFile(root *workspace.FileNode) string {
	if found := findAssemblyFile(root, false); found != "" {
		return found
	}
	return findAssemblyFile(root, true)
}

func findAssemblyFile(node *workspace.FileNode, allowInclude bool) string {
	if node == nil {
		return ""
	}
	if !node.IsDir {
		if !node.IsAsm {
			return ""
		}
		if !allowInclude && strings.EqualFold(filepath.Ext(node.RelPath), ".inc") {
			return ""
		}
		return node.RelPath
	}
	for _, child := range node.Children {
		if found := findAssemblyFile(child, allowInclude); found != "" {
			return found
		}
	}
	return ""
}

func (c *Controller) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Controller) isDebugGenStale(gen uint64, requireDebugging bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.debugGen != gen {
		return true
	}
	return requireDebugging && !c.debugging
}

func (c *Controller) currentAssemblerLocked() toolchain.Kind {
	if len(c.assemblerList) == 0 {
		return toolchain.KindGAS
	}
	return c.assemblerList[c.assemblerIdx]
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

func (c *Controller) notify() {
	if c.invalidate != nil {
		c.invalidate()
	}
}

func cloneDebugSnapshot(in debug.Snapshot) debug.Snapshot {
	out := in
	out.Registers = slices.Clone(in.Registers)
	out.Flags = slices.Clone(in.Flags)
	out.Stack = slices.Clone(in.Stack)
	return out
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
