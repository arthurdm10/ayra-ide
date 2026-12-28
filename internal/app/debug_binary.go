package app

import (
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// fileStamp tells one version of a file from another.
type fileStamp struct{ size, mtime int64 }

// binaryTarget is a file to debug, with the metadata read from that version of
// it.
type binaryTarget struct {
	name, path string
	info       *toolchain.ELFInfo
	stamp      fileStamp
}

// binarySession is the live debug session of an opened binary.
type binarySession struct {
	binaryTarget
	ready bool   // the first stop was published: bias is final
	known bool   // bias is valid
	bias  uint64 // runtime address minus file address
}

// binaryBreakpoints are the breakpoints of one opened file. addrs holds sorted
// file addresses and is immutable: a change replaces it.
type binaryBreakpoints struct {
	stamp fileStamp // the version of the file the addresses belong to
	addrs []uint64
}

// insnStarts is what LaunchSpec.InsnStart answers from.
type insnStarts struct {
	breakpoints []uint64
	listing     *toolchain.Disassembly // nil unless it shows the debugged file
}

// binaryDebugState is the Controller's part for debugging opened binaries,
// guarded by Controller.mu except for insns.
type binaryDebugState struct {
	confirm      string // path awaiting confirmation
	confirmStamp fileStamp
	agreed       map[string]fileStamp // path -> version the user agreed to run
	breakpoints  map[string]binaryBreakpoints
	args         map[string]string // path -> arguments as typed, split at each start
	session      *binarySession
	// insns is read by the engine from any goroutine, possibly while c.mu is held.
	insns atomic.Pointer[insnStarts]
}

// entryHop carries a dynamic program from the loader stop to its entry point.
type entryHop struct {
	entry  uint64 // file address
	target uint64 // runtime address being run to; 0 before the loader stop
	output strings.Builder
	done   bool
}

// DebugBinary debugs the opened binary. The first call for each path, size and
// modification time only sets StateSnapshot.BinaryConfirm; the program runs
// once DebugBinary(true) answers that question, and later calls start at once.
// The file is never modified or deleted. A status message explains why a file
// cannot be debugged: nothing open or loaded, not an x86-64 executable or PIE,
// no execute permission, an unclosed quote in its arguments, or changed since it
// was disassembled (it is then reloaded). Calls while busy or after Close are
// ignored.
func (c *Controller) DebugBinary(confirmed bool) {
	c.mu.Lock()
	view := c.an.view
	t := binaryTarget{name: view.Name, path: view.Path, info: view.Info, stamp: c.an.stamp}
	if c.closed {
		c.mu.Unlock()
		return
	}
	if !view.Opened || view.Info == nil {
		c.refuseBinaryLocked(errors.New("open a binary and wait for its disassembly to debug it"))
		c.mu.Unlock()
		c.notify()
		return
	}
	c.mu.Unlock()
	c.debugBinary(t, confirmed)
}

// CancelDebugBinary drops the pending BinaryConfirm question without running
// anything.
func (c *Controller) CancelDebugBinary() {
	c.mu.Lock()
	c.bin.confirm = ""
	c.mu.Unlock()
	c.notify()
}

// SetBinaryArgs keeps text as the command-line arguments of the opened binary at
// path, for every later start and restart until the IDE quits; a live session is
// not affected. DebugBinary splits it, and refuses to start while a quote is
// unclosed.
func (c *Controller) SetBinaryArgs(path, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bin.args == nil {
		c.bin.args = make(map[string]string)
	}
	c.bin.args[path] = text
}

// splitArgs splits text into arguments by the quoting rules of sh, and leaves
// out the rest of sh: $, `, *, ~, <, >, |, ; and # are ordinary characters. It
// fails only on an unclosed quote.
func splitArgs(text string) ([]string, error) {
	var args []string
	var arg []byte
	var quote byte // the open quote, or 0
	started, escaped := false, false
	for _, b := range []byte(text) {
		switch {
		case escaped:
			// Between double quotes a backslash escapes only these.
			if quote == '"' && strings.IndexByte("\"\\$`", b) < 0 {
				arg = append(arg, '\\')
			}
			arg, escaped = append(arg, b), false
		case b == '\\' && quote != '\'':
			started, escaped = true, true
		case quote != 0 && b == quote:
			quote = 0
		case quote != 0:
			arg = append(arg, b)
		case b == '"' || b == '\'':
			started, quote = true, b
		case strings.IndexByte(" \t\r\n", b) < 0:
			started, arg = true, append(arg, b)
		case started:
			args = append(args, string(arg))
			started, arg = false, arg[:0]
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c in the program arguments", quote)
	}
	if escaped {
		arg = append(arg, '\\')
	}
	if started {
		args = append(args, string(arg))
	}
	return args, nil
}

func (c *Controller) refuseBinaryLocked(err error) {
	c.navFailedLocked(err)
	c.appendLogLocked("[debug] " + printable(err.Error()))
}

// qualifies reports why the file behind t cannot be run under the debugger.
func qualifies(t binaryTarget, mode os.FileMode) error {
	i := t.info
	switch {
	case i.Machine != elf.EM_X86_64.String() || i.Class != 64:
		return fmt.Errorf("%s is not an x86-64 program (%s, %d-bit)", t.name, i.Machine, i.Class)
	case i.Type == "REL":
		return fmt.Errorf("%s is an object file: link it first", t.name)
	case i.Type != "EXEC" && (i.Type != "DYN" || i.Entry == 0 || !i.PIE):
		return fmt.Errorf("%s is not a program (a shared library or core file)", t.name)
	case !mode.IsRegular() || mode.Perm()&0o111 == 0:
		return fmt.Errorf("%s has no execute permission", t.name)
	}
	return nil
}

// debugBinary checks t and asks for confirmation, or launches it.
func (c *Controller) debugBinary(t binaryTarget, confirmed bool) {
	st, statErr := os.Stat(t.path)

	c.mu.Lock()
	defer c.notify()
	defer c.mu.Unlock()
	if c.refuseBusyLocked() {
		return
	}
	if statErr != nil {
		c.refuseBinaryLocked(statErr)
		return
	}
	if (fileStamp{st.Size(), st.ModTime().UnixNano()}) != t.stamp {
		c.bin.confirm = ""
		if c.an.view.Opened && c.an.view.Path == t.path {
			c.loadAnalysisLocked()
		}
		c.refuseBinaryLocked(fmt.Errorf("%s changed on disk: debug it again once it is reloaded", t.name))
		return
	}
	if err := qualifies(t, st.Mode()); err != nil {
		c.refuseBinaryLocked(err)
		return
	}
	if !c.debugAvail || c.dbg == nil {
		c.refuseBinaryLocked(errors.New("debugger is not available"))
		return
	}
	args, err := splitArgs(c.bin.args[t.path])
	if err != nil {
		c.refuseBinaryLocked(err)
		return
	}
	if agreed, ok := c.bin.agreed[t.path]; !ok || agreed != t.stamp {
		if !confirmed || c.bin.confirm != t.path || c.bin.confirmStamp != t.stamp {
			c.bin.confirm, c.bin.confirmStamp = t.path, t.stamp
			return
		}
		if c.bin.agreed == nil {
			c.bin.agreed = make(map[string]fileStamp)
		}
		c.bin.agreed[t.path] = t.stamp
	}
	c.bin.confirm = ""
	c.launchBinaryLocked(t, args)
}

// launchBinaryLocked replaces any session with one debugging t, run with args.
func (c *Controller) launchBinaryLocked(t binaryTarget, args []string) {
	c.busy = true
	// Read first: stopDebugLocked forgets the session's flavor.
	syntax := c.disasmFlavor
	if syntax == "" {
		syntax = c.analysisSyntax
	}
	if syntax == "" {
		syntax = "intel"
	}
	wasDebugging, dbg, prevBuild := c.stopDebugLocked()
	gen := c.debugGen
	c.debugReplay = false
	c.debugState = DebugStarting
	c.statusKind, c.statusText = statusWarn, "Starting debugger..."
	c.resumeErr = ""
	s := &binarySession{binaryTarget: t}
	c.bin.session = s
	c.publishInsnStartsLocked()
	stdin := c.debugStdin

	c.wg.Go(func() {
		launched := false
		defer func() {
			if !launched {
				c.mu.Lock()
				if c.debugGen == gen && c.debugState == DebugStarting {
					c.debugState, c.bin.session = DebugIdle, nil
				}
				c.mu.Unlock()
			}
			c.finishBusy()
		}()
		if wasDebugging {
			dbg.Stop()
		}
		if prevBuild != nil {
			_ = prevBuild.Cleanup()
		}

		lp := launchPlan{
			// An empty WorkDir makes Cleanup a no-op: the file is the user's.
			br:     &toolchain.BuildResult{BinaryPath: t.path, BinarySize: t.stamp.size},
			binary: true,
			prepare: func(*consoleSession) (debug.LaunchSpec, string, bool) {
				return debug.LaunchSpec{
					BinaryPath: t.path,
					Args:       args,
					WorkDir:    filepath.Dir(t.path),
					StdinPath:  stdin,
					Syntax:     syntax,
					InsnStart:  c.insnStart,
				}, "", true
			},
		}
		if t.info.Dynamic {
			lp.hop = &entryHop{entry: t.info.Entry}
		}
		launched = c.launchDebugLockedOut(gen, lp)
	})
}

// fileAddr converts a runtime address to the debugged file's, and reports
// whether it lies in one of its segments.
func (s *binarySession) fileAddr(addr uint64) (uint64, bool) {
	if !s.known || addr < s.bias {
		return 0, false
	}
	file := addr - s.bias
	return file, slices.ContainsFunc(s.info.Loads, func(p elf.ProgHeader) bool {
		return file >= p.Vaddr && file-p.Vaddr < p.Memsz
	})
}

// viewShowsSessionLocked reports whether the view lists the very version of the
// file the session is running. Only then do the listing's addresses mean
// anything in that process: a file rebuilt and reloaded has the same path.
func (c *Controller) viewShowsSessionLocked() bool {
	s := c.bin.session
	return s != nil && c.an.view.Path == s.path && c.an.stamp == s.stamp
}

// sessionBreakpointsLocked returns the stored breakpoints of the version of the
// file the session is running, nil when those stored are for another one.
func (c *Controller) sessionBreakpointsLocked() []uint64 {
	s := c.bin.session
	if s == nil || c.bin.breakpoints[s.path].stamp != s.stamp {
		return nil
	}
	return c.bin.breakpoints[s.path].addrs
}

// hopToEntry handles the events of a dynamic program until it reaches its
// entry point, and reports whether ev is to be dropped. Nothing of the loader
// stop is published. GDB's messages are held back, and returned in h.output
// only when the hop did not end as planned.
func (c *Controller) hopToEntry(gen uint64, h *entryHop, ev *debug.Event) bool {
	switch ev.Kind {
	case debug.EventOutput:
		h.output.WriteString(ev.Text)
		return true
	case debug.EventRunning:
		return true
	case debug.EventStopped:
	default:
		h.done = true
		return false
	}
	snap := &ev.Snapshot
	if h.target == 0 {
		if c.isDebugGenStale(gen) {
			return true
		}
		err := errors.New("the load address is unknown")
		if snap.LoadBiasKnown {
			h.target = snap.LoadBias + h.entry
			if snap.RIP == h.target {
				h.done = true
				return false
			}
			if err = c.dbg.RunToAddress(h.target); err == nil {
				return true
			}
		}
		h.done = true
		if !c.isDebugGenStale(gen) {
			c.AppendLog("[debug] stopped in the program loader, not at the entry point: " + err.Error())
		}
		return false
	}
	h.done = true
	if snap.RIP == h.target {
		// Arriving is the program's first stop: nothing changed "since" the loader.
		h.output.Reset()
		snap.StopReason, snap.PreviousInsn, snap.FlagReasons = "entry", "", nil
		snap.ABI = debug.ABIReport{}
		for i := range snap.Registers {
			snap.Registers[i].Changed = false
		}
		for i := range snap.Flags {
			snap.Flags[i].Changed = false
		}
		for i := range snap.SIMD {
			snap.SIMD[i].Changed = false
		}
	} else if !c.isDebugGenStale(gen) {
		c.AppendLog("[debug] stopped before the entry point")
	}
	return false
}

// binaryStopLocked follows a published stop of a binary session: the first one
// fixes the load bias and hands over the breakpoints, and a new RIP moves the
// selection of the listing without adding to the navigation history.
func (c *Controller) binaryStopLocked(snap debug.Snapshot, moved bool) {
	s := c.bin.session
	if s == nil {
		return
	}
	if !s.ready {
		s.ready, s.known, s.bias = true, snap.LoadBiasKnown, snap.LoadBias
		switch bps := c.sessionBreakpointsLocked(); {
		case len(bps) == 0:
		case !s.known:
			c.appendLogLocked("[debug] breakpoints not set: the load address is unknown")
		default:
			for _, a := range bps {
				c.addrBPs[a+s.bias] = struct{}{}
			}
			c.addrWant++
		}
	}
	pc, inside := s.fileAddr(snap.RIP)
	view := &c.an.view
	if !moved || !inside || !c.viewShowsSessionLocked() || view.Listing == nil {
		return
	}
	// A failure means the address is not code of the file (or not yet listed):
	// the live window shows it, so there is nothing to report.
	_ = c.gotoLocked(pc, "", navFollow)
	c.syncGraphLocked()
}

// ToggleBinaryBreakpoint sets or clears a breakpoint at a file address of the
// opened binary, while idle or debugging it. Setting one needs an anchored
// listing with an instruction starting there; otherwise a status message says
// so. It stays valid through navigation and reloads, and is dropped when the
// file changes. When the session runs an older version of the file than the one
// listed, the breakpoint is kept for the new file's next session and nothing is
// sent to the running one. Calls without an opened binary are ignored.
func (c *Controller) ToggleBinaryBreakpoint(fileAddr uint64) {
	c.mu.Lock()
	view := c.an.view
	if c.closed || !view.Opened {
		c.mu.Unlock()
		return
	}
	_, was := slices.BinarySearch(c.bin.breakpoints[view.Path].addrs, fileAddr)
	if !was && !startsInsn(view.Listing, fileAddr) {
		c.refuseBinaryLocked(fmt.Errorf("no breakpoint at 0x%x: it is not a known instruction start here (go to a symbol or the entry point first)", fileAddr))
		c.mu.Unlock()
		c.notify()
		return
	}
	c.setBinaryBreakpointLocked(view.Path, fileAddr, !was)
	if s := c.bin.session; s != nil && s.ready && s.known && c.viewShowsSessionLocked() {
		addr := fileAddr + s.bias
		_, wasSent := c.addrBPs[addr]
		if was {
			delete(c.addrBPs, addr)
		} else {
			c.addrBPs[addr] = struct{}{}
		}
		if wasSent == was {
			gen := c.debugGen
			c.addrWant++
			c.wg.Go(func() { c.syncAddressBreakpoints(gen, addr, was) })
		}
	}
	c.mu.Unlock()
	c.notify()
}

// startsInsn reports whether l is trustworthy and has an instruction at addr.
func startsInsn(l *toolchain.Disassembly, addr uint64) bool {
	if l == nil || !l.Anchored {
		return false
	}
	i, ok := l.Find(addr, -1)
	return ok && l.Insns[i].Addr == addr
}

func (c *Controller) setBinaryBreakpointLocked(path string, addr uint64, set bool) {
	b := c.bin.breakpoints[path]
	i, found := slices.BinarySearch(b.addrs, addr)
	switch {
	case found == set:
		return
	case set:
		if len(b.addrs) == 0 {
			b.stamp = c.an.stamp
		}
		b.addrs = slices.Insert(slices.Clone(b.addrs), i, addr)
	default:
		b.addrs = slices.Delete(slices.Clone(b.addrs), i, i+1)
	}
	if c.bin.breakpoints == nil {
		c.bin.breakpoints = make(map[string]binaryBreakpoints)
	}
	c.bin.breakpoints[path] = b
	c.publishInsnStartsLocked()
}

// mirrorBinaryBreakpointLocked makes the file's breakpoints agree with the
// session's address breakpoint at addr, after the live window toggled it or the
// debugger refused it. An address the listing cannot vouch for stays a
// breakpoint of this session only, and breakpoints stored for another version of
// the file are left alone.
func (c *Controller) mirrorBinaryBreakpointLocked(addr uint64) {
	s := c.bin.session
	if s == nil || !s.ready {
		return
	}
	file, inside := s.fileAddr(addr)
	if !inside {
		return
	}
	_, set := c.addrBPs[addr]
	if set && (!c.viewShowsSessionLocked() || !startsInsn(c.an.view.Listing, file)) {
		return
	}
	if !set && c.sessionBreakpointsLocked() == nil {
		return
	}
	c.setBinaryBreakpointLocked(s.path, file, set)
}

// binaryListingLocked records which version of the opened file is listed, and
// drops breakpoints set on another one: their addresses mean nothing in it.
func (c *Controller) binaryListingLocked(stamp fileStamp) {
	c.an.stamp = stamp
	view := c.an.view
	if b := c.bin.breakpoints[view.Path]; view.Opened && len(b.addrs) > 0 && b.stamp != stamp {
		delete(c.bin.breakpoints, view.Path)
		c.appendLogLocked(fmt.Sprintf("[binary] %s changed on disk: its breakpoints were removed", view.Name))
	}
	c.publishInsnStartsLocked()
}

// publishInsnStartsLocked must follow every change of the listing or of the
// debugged file's breakpoints.
func (c *Controller) publishInsnStartsLocked() {
	s := c.bin.session
	if s == nil {
		return
	}
	v := &insnStarts{breakpoints: c.sessionBreakpointsLocked()}
	if c.viewShowsSessionLocked() {
		v.listing = c.an.view.Listing
	}
	c.bin.insns.Store(v)
}

// insnStart is LaunchSpec.InsnStart: it must not take c.mu.
func (c *Controller) insnStart(fileAddr uint64) bool {
	v := c.bin.insns.Load()
	if v == nil {
		return false
	}
	_, set := slices.BinarySearch(v.breakpoints, fileAddr)
	return set || startsInsn(v.listing, fileAddr)
}
