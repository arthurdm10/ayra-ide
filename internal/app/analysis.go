package app

import (
	"cmp"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// Analysis is the binary shown in the static disassembly. Its pointers are
// immutable and shared by every snapshot.
type Analysis struct {
	Name    string // file name for an opened binary, the document's name for a build
	Path    string // file to read; a private copy for a build
	Opened  bool   // opened by the user, not built here
	OpenSeq uint64 // +1 when the user opens a binary, even the one shown, so that the UI brings it into view
	Info    *toolchain.ELFInfo
	Listing *toolchain.Disassembly
	Busy    bool
	Err     string // last failure; an earlier Listing stays available
	Seq     uint64 // +1 when Listing changes
	// Partial reports that Listing does not cover the whole file: it was cut at
	// the output cap, or is a window that starts further in.
	Partial bool
	Earlier bool // ListEarlier has code to show before Listing

	Selected   int    // index into Listing.Insns; -1 = none
	NavSeq     uint64 // +1 when the view should scroll to Selected
	CanBack    bool   // BinaryBack has somewhere to go
	CanForward bool   // BinaryForward has somewhere to go

	Query     string // last search of Listing
	Searching bool   // Hits are not there yet
	Hits      []int  // indexes into Listing.Insns matching Query; immutable
	HitsMore  bool   // more instructions match than Hits holds
	SearchErr string // why Query could not be searched

	// Graph is the control-flow graph containing Selected, or the entry point
	// when nothing is selected. It is nil unless SetGraphOpen(true), and always
	// belongs to Listing. While GraphBusy it may still be the previous one.
	Graph        *toolchain.CFG
	GraphBusy    bool   // a graph is being built
	GraphErr     string // why Graph is missing or does not hold the selection
	GraphCallers int    // direct calls to Graph's entry; 0 without a graph
}

// analysisTarget is a file that can be analyzed.
type analysisTarget struct {
	name, path string
	syntax     string // used until the user chooses one
	err        string // why the build after this one could not be copied here
}

type analysisKey struct {
	path        string
	size, mtime int64
	opts        toolchain.DisasmOptions
}

var errNoListing = errors.New("no disassembly to navigate")

const (
	// maxNavHistory bounds the back and forward stacks.
	maxNavHistory = 100
	// maxSearchHits bounds Analysis.Hits.
	maxSearchHits = 1000
	// symbolReach is how far before an address its symbol may be for a new
	// window to start there, so that decoding begins at a known instruction.
	symbolReach = 1 << 20
	// earlierShare is the output allowed for each byte of code before the first
	// row, so that a window opened by ListEarlier normally reaches that row: a
	// byte prints as 10 to 20 on average, and as about 40 in a run of nops.
	earlierShare = 64
	// defaultMaxOutput is what toolchain.DisasmOptions.MaxOutput = 0 stands for.
	defaultMaxOutput = 32 << 20
)

// analysisWindow is the part of the file a listing covers. The zero value is
// the whole file, up to the output cap.
type analysisWindow struct {
	section            string // object files only, where addresses repeat
	start              uint64
	hasStart, anchored bool
}

// navLoc is a place in the file. It holds an address, not an index, so that it
// survives a syntax change.
type navLoc struct {
	section int // header index, object files only
	addr    uint64
	win     analysisWindow // the window it was seen in, or to load for it
}

type navKind int

const (
	navJump navKind = iota
	navContinue
	navBack
	navForward
	navFollow // the debugger's RIP: no history
)

// pendingNav is a navigation waiting for its window to load.
type pendingNav struct {
	dest, from navLoc
	kind       navKind
}

type analysisEntry struct {
	key     analysisKey
	info    *toolchain.ELFInfo
	listing *toolchain.Disassembly
	main    inferredMain
}

// inferredMain is what toolchain.InferredMain found for a listing. It may read
// the file, so it is found when the listing is loaded and not when it is asked for.
type inferredMain struct {
	addr uint64
	ok   bool
}

// analysisState is the Controller's analysis target, guarded by Controller.mu.
type analysisState struct {
	view      Analysis
	enabled   bool           // builds are analyzed; see EnableBuildAnalysis
	build     analysisTarget // last successful build
	opened    analysisTarget // shown instead of build while view.Opened
	logged    bool           // the opened binary's line is in the console
	dir       string         // private copies of built binaries
	cache     []analysisEntry
	main      inferredMain       // of view.Listing
	cancel    context.CancelFunc // cancels the load under way
	gen       uint64             // discards the results of earlier loads
	maxOutput int64              // toolchain.DisasmOptions.MaxOutput

	stamp         fileStamp      // version of the file view.Listing shows
	win, shownWin analysisWindow // window to load next, window of view.Listing
	nav           *pendingNav    // applied when win has loaded

	searchCancel context.CancelFunc // cancels the search under way
	searchGen    uint64             // discards the results of earlier searches

	graphOpen   bool
	graphCancel context.CancelFunc // cancels the build under way
	graphGen    uint64             // discards the results of earlier builds
	graphReq    graphRequest       // last build started and not abandoned

	back, forward []navLoc
}

// graphRequest is what a graph was built for, so that it is not built twice.
type graphRequest struct {
	listing *toolchain.Disassembly
	insn    int
}

// buildCopy is a built binary saved before its build directory is deleted.
type buildCopy struct {
	path, syntax string
	err          error
}

// OpenBinary shows the static disassembly of the ELF file at path, which stays
// shown until CloseBinary whatever is built meanwhile. The file is only read,
// and a relative path starts at the open folder.
// It loads in the background; a file that cannot be analyzed sets Analysis.Err.
// Blank paths and calls after Close are ignored.
func (c *Controller) OpenBinary(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	c.mu.Lock()
	root := c.ws.Root()
	c.mu.Unlock()
	if !filepath.IsAbs(path) && root != "" {
		path = filepath.Join(root, path)
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if !c.an.view.Opened || c.an.opened.path != path {
		c.an.opened = analysisTarget{name: printable(filepath.Base(path)), path: path, syntax: "intel"}
		c.an.logged = false
		c.showTargetLocked(c.an.opened, true)
	}
	c.an.view.OpenSeq++
	// Reopening may find another file: an old window could miss all of it.
	c.an.win, c.an.nav = analysisWindow{}, nil
	c.loadAnalysisLocked()
	c.mu.Unlock()
	c.notify()
}

// CloseBinary leaves the opened binary and shows the last build again, or
// nothing when there is none. It does nothing when no binary is open.
func (c *Controller) CloseBinary() {
	c.mu.Lock()
	if c.closed || !c.an.view.Opened {
		c.mu.Unlock()
		return
	}
	c.an.opened = analysisTarget{}
	c.showTargetLocked(c.an.build, false)
	if c.an.build.path != "" {
		c.loadAnalysisLocked()
	}
	c.mu.Unlock()
	c.notify()
}

// EnableBuildAnalysis makes every later successful build load its disassembly.
// Only the window calls it: --headless and --grade share this controller and
// must not run objdump.
func (c *Controller) EnableBuildAnalysis() {
	c.mu.Lock()
	c.an.enabled = true
	c.mu.Unlock()
}

// showTargetLocked replaces the shown file with t, dropping everything known
// about the previous one, including its load under way.
func (c *Controller) showTargetLocked(t analysisTarget, opened bool) {
	if c.an.cancel != nil {
		c.an.cancel()
	}
	c.an.gen++
	c.stopSearchLocked()
	c.dropGraphLocked()
	c.an.cache = nil
	c.bin.confirm = ""
	seq := c.an.view.Seq
	if c.an.view.Listing != nil {
		seq++
	}
	c.an.view = Analysis{Name: t.name, Path: t.path, Opened: opened, OpenSeq: c.an.view.OpenSeq, Seq: seq, Selected: -1, NavSeq: c.an.view.NavSeq, Err: t.err}
	c.resetNavLocked()
}

// stageBuildAnalysis copies the binary of a successful build, which the caller
// deletes on return. It returns nil when builds are not analyzed. It reads
// files, so call it without holding c.mu.
func (c *Controller) stageBuildAnalysis(plan buildPlan, br *toolchain.BuildResult) *buildCopy {
	if br == nil || br.BinaryPath == "" {
		return nil
	}
	c.mu.Lock()
	if !c.an.enabled || c.closed {
		c.mu.Unlock()
		return nil
	}
	var err error
	if c.an.dir == "" {
		c.an.dir, err = os.MkdirTemp("", "ayra-ide-analysis-*")
	}
	dir := c.an.dir
	c.mu.Unlock()

	b := &buildCopy{syntax: "att", err: err}
	if b.err == nil {
		b.path, b.err = copyToDir(dir, br.BinaryPath)
	}
	if lang.DetectSyntaxFlavor(builtSourceText(plan.Req.Source, br.SourcePath), string(br.Assembler)) == lang.SyntaxIntel {
		b.syntax = "intel"
	}
	return b
}

func copyToDir(dir, src string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }() // read-only
	out, err := os.CreateTemp(dir, "build-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

// commitBuildAnalysisLocked makes b the build target and loads it, unless an
// opened binary is shown.
func (c *Controller) commitBuildAnalysisLocked(b *buildCopy, name string) {
	if b.err != nil {
		// The build before it stays listed, under this error.
		c.an.build.err = printable(b.err.Error())
		if !c.an.view.Opened {
			c.an.view.Err = c.an.build.err
		}
		return
	}
	if c.an.build.path != "" {
		_ = os.Remove(c.an.build.path) // Close removes the directory anyway
	}
	c.an.build = analysisTarget{name: printable(name), path: b.path, syntax: b.syntax}
	if c.an.view.Opened {
		return
	}
	c.an.cache = nil
	if c.an.view.Name != c.an.build.name {
		c.an.view.Selected = -1
	}
	c.an.view.Name, c.an.view.Path = c.an.build.name, b.path
	c.resetNavLocked() // the addresses of the previous binary mean nothing here
	c.loadAnalysisLocked()
}

// shownTargetLocked is the file the view is of.
func (c *Controller) shownTargetLocked() analysisTarget {
	if c.an.view.Opened {
		return c.an.opened
	}
	return c.an.build
}

// loadAnalysisLocked loads the shown target in the background, replacing any
// load under way.
func (c *Controller) loadAnalysisLocked() {
	t := c.shownTargetLocked()
	if c.an.cancel != nil {
		c.an.cancel()
	}
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.an.cancel = cancel
	c.an.gen++
	gen := c.an.gen
	win := c.an.win
	opts := toolchain.DisasmOptions{
		Syntax:  cmp.Or(c.analysisSyntax, t.syntax),
		Section: win.section, Start: win.start, HasStart: win.hasStart, StartAnchored: win.anchored,
		MaxOutput: c.an.maxOutput,
	}
	c.an.view.Busy, c.an.view.Err = true, t.err

	c.wg.Go(func() {
		defer cancel()
		e, err := c.readAnalysis(ctx, t.path, opts)

		c.mu.Lock()
		if c.closed || gen != c.an.gen {
			c.mu.Unlock()
			return
		}
		view := &c.an.view
		view.Busy = false
		if err != nil {
			c.an.win, c.an.nav = c.an.shownWin, nil
			view.Err = printable(err.Error())
			if view.Opened {
				c.appendLogLocked(fmt.Sprintf("[binary] %s: %s", view.Name, view.Err))
			}
		} else {
			c.showListingLocked(e, win)
			if view.Listing == e.listing {
				// Most recent first: the listing shown and the one before it, which
				// a window that missed its destination must not push out.
				c.an.cache = slices.DeleteFunc(c.an.cache, func(old analysisEntry) bool { return old.key == e.key })
				c.an.cache = slices.Insert(c.an.cache, 0, e)
				c.an.cache = c.an.cache[:min(len(c.an.cache), 2)]
			}
			if view.Opened && !c.an.logged {
				c.an.logged = true
				partial := ""
				if e.listing.Truncated {
					partial = " (partial)"
				}
				c.appendLogLocked(fmt.Sprintf("[binary] %s: %s instructions%s", view.Name, groupThousands(len(e.listing.Insns)), partial))
			}
		}
		c.mu.Unlock()
		c.notify()
	})
}

// showListingLocked makes a loaded window the one shown, completing the
// navigation that asked for it. A window that turns out not to hold the
// destination is dropped and the previous listing stays.
func (c *Controller) showListingLocked(e analysisEntry, win analysisWindow) {
	view := &c.an.view
	if view.Listing != nil && c.an.stamp != (fileStamp{e.key.size, e.key.mtime}) {
		// History, windows and a pending navigation belong to the old file.
		c.resetNavLocked()
		if win != (analysisWindow{}) {
			c.loadAnalysisLocked()
			return
		}
	}
	nav := c.an.nav
	sel := view.Selected
	if nav != nil {
		i, ok := findLoc(e.info, e.listing, nav.dest)
		if !ok && nav.kind == navContinue && len(e.listing.Insns) > 0 {
			i, ok = 0, true // only padding or a section gap lies between
		}
		if !ok && nav.kind != navContinue && (!win.hasStart || win.start != nav.dest.addr) {
			// The window ended before the address: start at the address itself.
			c.an.win = analysisWindow{section: cmp.Or(win.section, sectionName(e.info, nav.dest.section)), start: nav.dest.addr, hasStart: true, anchored: nav.kind == navFollow}
			c.loadAnalysisLocked()
			return
		}
		c.an.nav = nil
		if !ok {
			c.an.win = c.an.shownWin
			c.navFailedLocked(fmt.Errorf("0x%x has no instruction to show", nav.dest.addr))
			return
		}
		sel = i
	} else if old := view.Listing; old != e.listing && old != nil && sel >= 0 && sel < len(old.Insns) {
		in := old.Insns[sel]
		sel = -1
		if i, ok := e.listing.Find(in.Addr, sameSection(old, e.listing, in.Section)); ok {
			sel = i
		}
	}
	changed := view.Listing != e.listing
	if changed {
		view.Seq++
		c.dropGraphLocked() // it indexes the previous listing
	}
	view.Info, view.Listing, view.Selected = e.info, e.listing, sel
	c.an.main = e.main
	if changed && view.Query != "" {
		c.searchLocked(view.Query) // Hits index the listing they were found in
	}
	c.an.shownWin = win
	view.Partial = e.listing.Truncated || win != (analysisWindow{})
	view.Earlier = win.hasStart && len(e.listing.Insns) > 0 && e.listing.Insns[0].Addr > codeStart(e.info)
	c.binaryListingLocked(fileStamp{e.key.size, e.key.mtime})
	if nav != nil {
		c.applyNavLocked(nav, sel)
	}
	c.syncGraphLocked()
}

// SelectInsn selects instruction i of the listing. Other values are ignored.
func (c *Controller) SelectInsn(i int) {
	c.mu.Lock()
	if l := c.an.view.Listing; c.closed || l == nil || i < 0 || i >= len(l.Insns) {
		c.mu.Unlock()
		return
	}
	c.an.view.Selected = i
	c.syncGraphLocked()
	c.mu.Unlock()
	c.notify()
}

// GotoBinary selects the instruction at expr: a symbol, symbol+offset, or a
// hexadecimal address (0x401000, 401000h or 401000; a symbol of that name
// wins). In a file without a main symbol, "main" is the address
// toolchain.InferredMain finds, and the console says that it was inferred. An
// address outside the loaded window loads another one in the background. It fails,
// and says so on the status line, for an empty or unknown expression, a data
// address, an address outside the file, or with no listing.
func (c *Controller) GotoBinary(expr string) error {
	return c.navigate(func() error { return c.gotoExprLocked(strings.TrimSpace(expr)) })
}

// GotoSymbol goes to sym, taken from Analysis.Info. Unlike GotoBinary with its
// name, it reaches the one meant of several symbols sharing a name. It fails as
// GotoBinary does.
func (c *Controller) GotoSymbol(sym toolchain.ELFSymbol) error {
	return c.navigate(func() error {
		if c.closed || c.an.view.Listing == nil {
			return errNoListing
		}
		if err := checkPlaced(c.an.view.Info, sym); err != nil {
			return err
		}
		return c.gotoLocked(sym.Addr, sym.Index, navJump)
	})
}

// GotoInsn selects instruction i of the listing, such as a reference or a
// search hit, as a jump that BinaryBack undoes. It fails as GotoBinary does,
// and for an i outside the listing.
func (c *Controller) GotoInsn(i int) error {
	return c.navigate(func() error {
		l := c.an.view.Listing
		if c.closed || l == nil {
			return errNoListing
		}
		if i < 0 || i >= len(l.Insns) {
			return errors.New("no such instruction")
		}
		c.jumpToInsnLocked(i)
		return nil
	})
}

// jumpToInsnLocked jumps to instruction i of the shown listing. Looking its
// address up again could find another section's: names repeat in object files.
func (c *Controller) jumpToInsnLocked(i int) {
	in := c.an.view.Listing.Insns[i]
	dest := navLoc{addr: in.Addr, win: c.an.shownWin}
	if c.an.view.Info.Type == "REL" {
		dest.section = c.an.view.Listing.Header(in.Section)
	}
	nav := &pendingNav{dest: dest, from: c.hereLocked(), kind: navJump}
	c.dropPendingLocked()
	c.applyNavLocked(nav, i)
}

// SearchBinary searches the listing for query, as Disassembly.Search reads it,
// in the background; Analysis.Hits holds at most 1,000 results. It replaces any
// search under way, and is repeated when the listing changes. A blank query
// clears the results. It does nothing without a listing.
func (c *Controller) SearchBinary(query string) {
	c.mu.Lock()
	if c.closed || c.an.view.Listing == nil {
		c.mu.Unlock()
		return
	}
	c.searchLocked(query)
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) stopSearchLocked() {
	if c.an.searchCancel != nil {
		c.an.searchCancel()
	}
	c.an.searchGen++
}

func (c *Controller) searchLocked(query string) {
	c.stopSearchLocked()
	view := &c.an.view
	view.Query, view.Hits, view.HitsMore, view.SearchErr = query, nil, false, ""
	view.Searching = strings.TrimSpace(query) != ""
	if !view.Searching {
		return
	}
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.an.searchCancel = cancel
	gen, listing := c.an.searchGen, view.Listing

	c.wg.Go(func() {
		defer cancel()
		hits, more, err := listing.Search(ctx, query, maxSearchHits)

		c.mu.Lock()
		if c.closed || gen != c.an.searchGen {
			c.mu.Unlock()
			return
		}
		view := &c.an.view
		view.Searching, view.Hits, view.HitsMore = false, hits, more
		if err != nil {
			view.SearchErr = printable(err.Error())
		}
		c.mu.Unlock()
		c.notify()
	})
}

// GotoRef selects the first instruction that refers to the data at addr, such
// as a string. Only the loaded window is searched, and an object file has no
// resolved references; it fails when no instruction is found.
func (c *Controller) GotoRef(addr uint64) error {
	return c.navigate(func() error {
		return c.gotoUserLocked(func(l *toolchain.Disassembly) int {
			// A branch to addr is not a use of the data there.
			refs := l.XrefsTo(addr, 0)
			if i := slices.IndexFunc(refs, func(x toolchain.Xref) bool { return x.Kind == toolchain.XrefData }); i >= 0 {
				return refs[i].From
			}
			return -1
		})
	})
}

// GotoImport selects the first use of the imported symbol name: a branch to its
// PLT stub or a call through its GOT slot; failing that, the first other
// reference to the slot, such as the stub itself.
// It fails as GotoRef does.
func (c *Controller) GotoImport(name string) error {
	return c.navigate(func() error {
		return c.gotoUserLocked(func(l *toolchain.Disassembly) int {
			if i, ok := l.ImportUse(c.an.view.Info, name); ok {
				return i
			}
			return -1
		})
	})
}

// gotoUserLocked goes to the instruction find returns, -1 for none.
func (c *Controller) gotoUserLocked(find func(*toolchain.Disassembly) int) error {
	l := c.an.view.Listing
	if c.closed || l == nil {
		return errNoListing
	}
	found := -1
	// Addresses of an object file are unrelated to its unfilled references.
	if c.an.view.Info.Type != "REL" {
		found = find(l)
	}
	switch {
	case found >= 0:
		c.jumpToInsnLocked(found)
		return nil
	case c.an.view.Partial:
		return errors.New("no direct reference found in the loaded part")
	}
	return errors.New("no direct reference found")
}

// SetGraphOpen says whether the control-flow graph is on screen: graphs are
// built only while it is. Analysis.Graph then follows the selection and the
// listing, built in the background. Closing drops the graph. Calls after Close
// are ignored.
func (c *Controller) SetGraphOpen(open bool) {
	c.mu.Lock()
	if c.closed || c.an.graphOpen == open {
		c.mu.Unlock()
		return
	}
	c.an.graphOpen = open
	if open {
		c.syncGraphLocked()
	} else {
		c.dropGraphLocked()
	}
	c.mu.Unlock()
	c.notify()
}

// stopGraphLocked abandons the build under way, if any.
func (c *Controller) stopGraphLocked() {
	if !c.an.view.GraphBusy {
		return
	}
	c.an.graphCancel()
	c.an.graphGen++
	c.an.graphReq = graphRequest{} // it may be asked for again
	c.an.view.GraphBusy = false
}

func (c *Controller) dropGraphLocked() {
	c.stopGraphLocked()
	c.an.graphReq = graphRequest{}
	view := &c.an.view
	view.Graph, view.GraphErr, view.GraphCallers = nil, "", 0
}

// syncGraphLocked starts building the graph the selection needs, if it is not
// shown or on its way. It must follow every change of the listing or selection.
func (c *Controller) syncGraphLocked() {
	view := &c.an.view
	l, info := view.Listing, view.Info
	if !c.an.graphOpen || c.closed || l == nil || len(l.Insns) == 0 {
		return
	}
	insn := view.Selected
	if insn < 0 || insn >= len(l.Insns) {
		insn, _ = l.Find(info.Entry, -1) // 0 when the window lacks the entry point
	}
	if view.Graph != nil {
		if _, ok := view.Graph.BlockAt(insn); ok {
			c.stopGraphLocked()
			view.GraphErr = ""
			return
		}
	}
	req := graphRequest{l, insn}
	if req == c.an.graphReq {
		return
	}
	c.stopGraphLocked()
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.an.graphCancel, c.an.graphReq = cancel, req
	c.an.graphGen++
	gen := c.an.graphGen
	view.GraphBusy, view.GraphErr = true, ""

	c.wg.Go(func() {
		defer cancel()
		g, err := toolchain.ControlFlow(ctx, l, info, insn)
		callers := 0
		if err == nil {
			entry := l.Insns[g.Blocks[0].First]
			for _, x := range l.XrefsTo(entry.Addr, entry.Section) {
				if x.Kind == toolchain.XrefCall {
					callers++
				}
			}
		}

		c.mu.Lock()
		if c.closed || gen != c.an.graphGen {
			c.mu.Unlock()
			return
		}
		view := &c.an.view
		view.GraphBusy, view.Graph, view.GraphCallers = false, g, callers
		if err != nil {
			view.GraphErr = printable(err.Error())
		} else if _, ok := g.BlockAt(insn); !ok {
			// ControlFlow guarantees it; graphReq keeps this from looping.
			view.GraphErr = "the graph does not contain the selected instruction"
		}
		c.mu.Unlock()
		c.notify()
	})
}

// navigate runs a navigation under the lock and reports its failure on the
// status line.
func (c *Controller) navigate(move func() error) error {
	c.mu.Lock()
	err := move()
	if err != nil {
		c.navFailedLocked(err)
	}
	c.syncGraphLocked()
	c.mu.Unlock()
	c.notify()
	return err
}

func (c *Controller) gotoExprLocked(expr string) error {
	if c.closed || c.an.view.Listing == nil {
		return errNoListing
	}
	if expr == "" {
		return errors.New("enter an address or a symbol")
	}
	addr, section, err := resolveExpr(c.an.view.Info, expr)
	if err != nil && expr == "main" {
		if c.an.main.ok {
			if err := c.gotoLocked(c.an.main.addr, 0, navJump); err != nil {
				return err
			}
			c.appendLogLocked("main inferred from the call to __libc_start_main")
			return nil
		}
	}
	if err != nil {
		return err
	}
	return c.gotoLocked(addr, section, navJump)
}

// FollowInsn selects instruction i and goes where it points: its branch target,
// else the address it refers to, else the symbol it names. When there is
// nowhere to go, the status line says why.
func (c *Controller) FollowInsn(i int) {
	c.mu.Lock()
	l := c.an.view.Listing
	if c.closed || l == nil || i < 0 || i >= len(l.Insns) {
		c.mu.Unlock()
		return
	}
	c.an.view.Selected = i
	in, info := l.Insns[i], c.an.view.Info
	section := 0
	if info.Type == "REL" {
		section = l.Header(in.Section)
	}
	var err error
	switch {
	case in.HasTarget:
		err = c.gotoLocked(in.Target, section, navJump)
	case in.HasRef:
		err = c.gotoLocked(in.Ref, section, navJump)
	case in.Symbol != "":
		name, off := in.Symbol, int64(0)
		// "msg+0x8" of a relocation, unless a symbol is really called that.
		if _, whole := info.Lookup(name); !whole {
			if i := strings.LastIndexAny(name, "+-"); i > 0 {
				if n, parseErr := strconv.ParseInt(name[i:], 0, 64); parseErr == nil {
					name, off = name[:i], n
				}
			}
		}
		named := func(s toolchain.ELFSection) bool { return s.Name == name }
		if s, defined := info.Lookup(name); defined {
			if err = checkPlaced(info, s); err == nil {
				err = c.gotoLocked(s.Addr+uint64(off), s.Index, navJump)
			}
		} else if i := slices.IndexFunc(info.Sections, named); i >= 0 {
			// A relocation against a section symbol prints only the name.
			if slices.ContainsFunc(info.Sections[i+1:], named) {
				err = fmt.Errorf("several sections are named %s", name)
			} else {
				err = c.gotoLocked(info.Sections[i].Addr+uint64(off), info.Sections[i].Index, navJump)
			}
		} else {
			err = fmt.Errorf("%s is not defined in this file", name)
		}
	default:
		err = errors.New("nothing to follow on this instruction")
	}
	if err != nil {
		c.navFailedLocked(err)
	}
	c.syncGraphLocked()
	c.mu.Unlock()
	c.notify()
}

// ContinueListing loads the window that follows a truncated listing. It does
// nothing for a complete one.
func (c *Controller) ContinueListing() {
	c.mu.Lock()
	l := c.an.view.Listing
	if c.closed || l == nil || !l.Truncated || len(l.Insns) == 0 {
		c.mu.Unlock()
		return
	}
	last := l.Insns[len(l.Insns)-1]
	dest := navLoc{addr: last.Addr + uint64(last.Size)}
	if c.an.view.Info.Type == "REL" {
		dest.section = l.Header(last.Section)
	}
	dest.win = analysisWindow{section: sectionName(c.an.view.Info, dest.section), start: dest.addr, hasStart: true, anchored: l.Anchored}
	c.loadNavLocked(&pendingNav{dest: dest, from: c.hereLocked(), kind: navContinue})
	c.mu.Unlock()
	c.notify()
}

// ListEarlier loads a window with the code before the first instruction listed,
// and selects that instruction in it. It does nothing when there is none.
func (c *Controller) ListEarlier() {
	c.mu.Lock()
	l := c.an.view.Listing
	if c.closed || l == nil || !c.an.view.Earlier {
		c.mu.Unlock()
		return
	}
	info, first := c.an.view.Info, l.Insns[0]
	dest := navLoc{addr: first.Addr}
	if info.Type == "REL" {
		dest.section = l.Header(first.Section)
	}
	start := codeStart(info)
	if reach := uint64(cmp.Or(c.an.maxOutput, defaultMaxOutput)) / earlierShare; first.Addr-start > reach {
		start = firstKnownStart(info, dest.section, first.Addr-reach, first.Addr)
	}
	dest.win = analysisWindow{section: sectionName(info, dest.section), start: start, hasStart: true}
	c.loadNavLocked(&pendingNav{dest: dest, from: c.hereLocked(), kind: navContinue})
	c.mu.Unlock()
	c.notify()
}

// codeStart is the lowest address listed for a file: 0 for an object file, where
// every section starts there.
func codeStart(info *toolchain.ELFInfo) uint64 {
	low := uint64(math.MaxUint64)
	for _, s := range info.Sections {
		if s.Alloc && s.Exec && s.Size > 0 {
			low = min(low, s.Addr)
		}
	}
	if len(info.Sections) == 0 {
		for _, p := range info.Loads {
			if p.Flags&elf.PF_X != 0 && p.Filesz > 0 {
				low = min(low, p.Vaddr)
			}
		}
	}
	return low
}

// firstKnownStart is the first address in [from, to) where a code section or a
// symbol of one starts, or from when there is none. section is for object files
// only.
func firstKnownStart(info *toolchain.ELFInfo, section int, from, to uint64) uint64 {
	found := to
	for _, s := range info.Sections {
		if s.Alloc && s.Exec && s.Addr >= from && (section == 0 || s.Index == section) {
			found = min(found, s.Addr)
		}
	}
	i, _ := slices.BinarySearchFunc(info.Symbols, from, func(s toolchain.ELFSymbol, a uint64) int { return cmp.Compare(s.Addr, a) })
	for _, s := range info.Symbols[i:] {
		if s.Addr >= found {
			break
		}
		if s.Index == 0 || section != 0 && s.Index != section {
			continue
		}
		if sec, ok := sectionOf(info, s.Index, s.Addr); ok && sec.Exec {
			return s.Addr
		}
	}
	if found < to {
		return found
	}
	return from
}

// BinaryBack returns to the place left by the last jump. It does nothing when
// there is none.
func (c *Controller) BinaryBack() { c.stepHistory(navBack) }

// BinaryForward undoes a BinaryBack. It does nothing when there was none.
func (c *Controller) BinaryForward() { c.stepHistory(navForward) }

func (c *Controller) stepHistory(kind navKind) {
	c.mu.Lock()
	stack := c.an.back
	if kind == navForward {
		stack = c.an.forward
	}
	if c.closed || c.an.view.Listing == nil || len(stack) == 0 {
		c.mu.Unlock()
		return
	}
	nav := &pendingNav{dest: stack[len(stack)-1], from: c.hereLocked(), kind: kind}
	if i, ok := findLoc(c.an.view.Info, c.an.view.Listing, nav.dest); ok && nav.dest.win == c.an.shownWin {
		c.dropPendingLocked()
		c.applyNavLocked(nav, i)
	} else {
		c.loadNavLocked(nav)
	}
	c.syncGraphLocked()
	c.mu.Unlock()
	c.notify()
}

// gotoLocked selects the instruction at addr, loading a window around it when
// the shown one does not hold it. section is used for object files only; 0
// means the selected instruction's. kind is navJump, or navFollow for the
// debugger's RIP, which a window may start at: it is executing there.
func (c *Controller) gotoLocked(addr uint64, section int, kind navKind) error {
	l, info := c.an.view.Listing, c.an.view.Info
	rel := info.Type == "REL"
	if !rel {
		section = 0
	} else if sel := c.an.view.Selected; section == 0 && sel >= 0 && sel < len(l.Insns) {
		section = l.Header(l.Insns[sel].Section)
	}
	dest := navLoc{section: section, addr: addr, win: c.an.shownWin}
	nav := &pendingNav{dest: dest, from: c.hereLocked(), kind: kind}
	if i, ok := findLoc(info, l, dest); ok {
		c.dropPendingLocked()
		c.applyNavLocked(nav, i)
		return nil
	}

	win := analysisWindow{start: addr, hasStart: true}
	// Without section headers only objdump knows what is code.
	if len(info.Sections) > 0 {
		sec, ok := sectionOf(info, section, addr)
		switch {
		case !ok:
			return fmt.Errorf("0x%x is not in the file", addr)
		case !sec.Exec:
			return fmt.Errorf("0x%x is data (%s)", addr, sec.Name)
		}
		if rel {
			nav.dest.section, win.section = sec.Index, sec.Name
		}
		// Symbols are sorted by address.
		for _, s := range slices.Backward(info.Symbols) {
			if s.Addr <= addr && s.Index == sec.Index {
				if addr-s.Addr < symbolReach {
					win.start = s.Addr
				}
				break
			}
		}
	}
	win.anchored = kind == navFollow && win.start == addr
	nav.dest.win = win
	c.loadNavLocked(nav)
	return nil
}

// loadNavLocked loads the window of nav's destination, then applies nav.
func (c *Controller) loadNavLocked(nav *pendingNav) {
	c.an.win, c.an.nav = nav.dest.win, nav
	c.loadAnalysisLocked()
}

// dropPendingLocked abandons a navigation still loading, which a newer one
// within the shown listing supersedes.
func (c *Controller) dropPendingLocked() {
	if c.an.nav == nil {
		return
	}
	c.an.win, c.an.nav = c.an.shownWin, nil
	c.loadAnalysisLocked()
}

// hereLocked is the selected instruction, or the first one, as a history entry.
func (c *Controller) hereLocked() navLoc {
	l := c.an.view.Listing
	if len(l.Insns) == 0 {
		return navLoc{win: c.an.shownWin}
	}
	sel := c.an.view.Selected
	if sel < 0 || sel >= len(l.Insns) {
		sel = 0
	}
	loc := navLoc{addr: l.Insns[sel].Addr, win: c.an.shownWin}
	if c.an.view.Info.Type == "REL" {
		loc.section = l.Header(l.Insns[sel].Section)
	}
	return loc
}

// applyNavLocked selects instruction i, where nav led, and records the move.
func (c *Controller) applyNavLocked(nav *pendingNav, i int) {
	push := func(stack []navLoc) []navLoc {
		stack = append(stack, nav.from)
		return stack[max(len(stack)-maxNavHistory, 0):]
	}
	switch nav.kind {
	case navFollow:
	case navBack:
		c.an.back = c.an.back[:max(len(c.an.back)-1, 0)]
		c.an.forward = push(c.an.forward)
	case navForward:
		c.an.forward = c.an.forward[:max(len(c.an.forward)-1, 0)]
		c.an.back = push(c.an.back)
	default:
		if in := c.an.view.Listing.Insns[i]; nav.kind == navJump && in.Addr != nav.dest.addr {
			c.appendLogLocked(fmt.Sprintf("0x%x is inside the instruction at 0x%x", nav.dest.addr, in.Addr))
		}
		if nav.from.addr != c.an.view.Listing.Insns[i].Addr || nav.from.section != nav.dest.section {
			c.an.back = push(c.an.back)
			c.an.forward = nil
		}
	}
	c.an.view.Selected = i
	c.an.view.NavSeq++
	c.an.view.CanBack, c.an.view.CanForward = len(c.an.back) > 0, len(c.an.forward) > 0
}

func (c *Controller) navFailedLocked(err error) {
	c.statusKind, c.statusText = statusWarn, printable(err.Error())
}

func (c *Controller) resetNavLocked() {
	c.an.win, c.an.shownWin, c.an.nav = analysisWindow{}, analysisWindow{}, nil
	c.an.back, c.an.forward = nil, nil
	c.an.view.CanBack, c.an.view.CanForward = false, false
}

// findLoc returns the instruction of d containing loc.
func findLoc(info *toolchain.ELFInfo, d *toolchain.Disassembly, loc navLoc) (int, bool) {
	sec := int32(-1)
	if loc.section != 0 {
		sec = int32(slices.Index(d.Headers, loc.section))
	}
	i, ok := d.Find(loc.addr, sec)
	// Sections of an object file overlap: another one's instruction is no match.
	if ok && info.Type == "REL" && loc.section != 0 && d.Insns[i].Section != sec {
		return 0, false
	}
	return i, ok
}

// sameSection is the section of d that matches section s of old: the same header
// under the same name, else, in a rebuilt file, the first of that name.
func sameSection(old, d *toolchain.Disassembly, s int32) int32 {
	for i, name := range d.Sections {
		if name == old.Sections[s] && d.Header(int32(i)) == old.Header(s) {
			return int32(i)
		}
	}
	return int32(slices.Index(d.Sections, old.Sections[s]))
}

// sectionName is the name of the section with header index, "" for none.
func sectionName(info *toolchain.ELFInfo, index int) string {
	for _, s := range info.Sections {
		if s.Index == index {
			return s.Name
		}
	}
	return ""
}

// sectionOf returns the loaded section with header index that contains addr or,
// when index is 0, any that does, preferring code.
func sectionOf(info *toolchain.ELFInfo, index int, addr uint64) (found toolchain.ELFSection, ok bool) {
	for _, s := range info.Sections {
		if !s.Alloc || addr < s.Addr || addr-s.Addr >= s.Size || index != 0 && s.Index != index {
			continue
		}
		if !ok || s.Exec {
			found, ok = s, true
		}
		if s.Exec {
			break
		}
	}
	return found, ok
}

// resolveExpr evaluates a GotoBinary expression. section is the symbol's header
// index, 0 for a plain address.
func resolveExpr(info *toolchain.ELFInfo, expr string) (addr uint64, section int, err error) {
	if s, ok := info.Lookup(expr); ok {
		return s.Addr, s.Index, checkPlaced(info, s)
	}
	if name, offset, ok := cutLast(expr, "+"); ok {
		s, found := info.Lookup(strings.TrimSpace(name))
		n, isHex := parseHex(offset)
		if found && isHex {
			return s.Addr + n, s.Index, checkPlaced(info, s)
		}
	}
	if n, ok := parseHex(expr); ok {
		return n, 0, nil
	}
	return 0, 0, fmt.Errorf("unknown symbol %q", expr)
}

// checkPlaced refuses a symbol of an object file that is in no section, such
// as a .equ constant: its value is not an address there.
func checkPlaced(info *toolchain.ELFInfo, s toolchain.ELFSymbol) error {
	if info.Type == "REL" && s.Section == "" {
		return fmt.Errorf("%s has no address in this object file", s.Name)
	}
	return nil
}

func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

// parseHex reads "0x401000", "401000h" or "401000".
func parseHex(s string) (uint64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	digits, prefixed := strings.CutPrefix(s, "0x")
	if !prefixed {
		digits = strings.TrimSuffix(s, "h")
	}
	n, err := strconv.ParseUint(digits, 16, 64)
	return n, err == nil
}

// readAnalysis returns the cached or freshly read analysis of path. A file
// that changes while it is read is read once more, so the metadata and the
// listing never come from two versions of it.
func (c *Controller) readAnalysis(ctx context.Context, path string, opts toolchain.DisasmOptions) (analysisEntry, error) {
	for range 2 {
		before, err := os.Stat(path)
		if err != nil {
			return analysisEntry{}, err
		}
		e := analysisEntry{key: analysisKey{path, before.Size(), before.ModTime().UnixNano(), opts}}

		c.mu.Lock()
		i := slices.IndexFunc(c.an.cache, func(old analysisEntry) bool { return old.key == e.key })
		if i >= 0 {
			e = c.an.cache[i]
		}
		c.mu.Unlock()
		if i >= 0 {
			return e, nil
		}

		e.info, err = toolchain.ReadELFInfo(path)
		if err == nil {
			e.listing, err = toolchain.Disassemble(ctx, path, opts)
		}
		if err == nil {
			e.main.addr, e.main.ok = toolchain.InferredMain(e.listing, e.info)
		}
		after, statErr := os.Stat(path)
		if statErr == nil && os.SameFile(before, after) && after.Size() == before.Size() && after.ModTime().Equal(before.ModTime()) {
			return e, err
		}
	}
	return analysisEntry{}, errors.New("file changed while it was read")
}

// printable replaces control characters, which file names may contain.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}

// groupThousands formats n >= 0 as "21,430".
func groupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
