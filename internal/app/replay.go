package app

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// RecordAndReplay builds like StartDebug, runs the program once under
// `rr record` on the console terminal, and opens a debug session that
// replays that run. Console input and Interrupt go to the program while it
// is recorded; Stop discards the recording.
func (c *Controller) RecordAndReplay(src, tabID string) {
	c.startDebug(src, tabID, startOptions{replay: true})
}

// maxIncbinBytes bounds what a start reads to compare incbin files. Past it the
// run is recorded again: size and time alone can hide a change.
const maxIncbinBytes = 256 << 20

// incbinSeed seeds the content hashes, which never leave the process.
var incbinSeed = maphash.MakeSeed()

// incbinStamp tells one content of an incbin file from another. The time still
// counts, for a file that is changed and put back while it is built.
type incbinStamp struct {
	fileStamp
	sum uint64
}

// recordedRun is what the recording in br's build directory was made from.
type recordedRun struct {
	br       *toolchain.BuildResult
	plan     buildPlan // Req.Source is the text that was built, also for a file on disk
	included []lang.IncludedSource
	// incbins stamps the files incbin lines can take in, by path.
	incbins map[string]incbinStamp
	// unsure is set when a file the build reads cannot be told, so that the
	// recording is not used again.
	unsure bool
}

// newRecordedRun describes a run of plan, whose main source is read from path
// when plan holds no text. root is the resolved source root. Call it before the
// build, so that a file changed during the build or the recording counts as
// changed, and off the frame loop: it reads files until ctx is done.
func newRecordedRun(ctx context.Context, br *toolchain.BuildResult, plan buildPlan, path, root string) recordedRun {
	plan.Req.Source = builtSourceText(plan.Req.Source, path)
	run := recordedRun{br: br, plan: plan, included: readIncludes(plan, plan.Req.Source, root)}
	run.stampIncbins(ctx, root)
	return run
}

// stampIncbins fills incbins from the lines of the built source and of every
// included one, looked up as the build does.
func (r *recordedRun) stampIncbins(ctx context.Context, root string) {
	assembler := string(r.plan.Assembler)
	var dirs []string
	if root != "" {
		dirs = slices.Concat(r.plan.Req.IncludePaths, flagIncludeDirs(r.plan.Assembler, r.plan.Req.ExtraAsm, root))
	}
	r.incbins = make(map[string]incbinStamp)
	left := int64(maxIncbinBytes)
	// stamp reports whether there is a file to build with. One that is there
	// but cannot be compared leaves the run unsure, whatever else is found.
	stamp := func(file string) bool {
		if _, ok := r.incbins[file]; ok {
			return true
		}
		if r.unsure {
			return false
		}
		st, err := stampFile(ctx, file, left)
		if err != nil {
			r.unsure = !errors.Is(err, fs.ErrNotExist)
			return false
		}
		left -= st.size
		r.incbins[file] = st
		return true
	}
	scan := func(id, text string) {
		if len(lang.UnnamedDirectives(id, text, assembler)) > 0 {
			r.unsure = true
		}
		// What an included file holds is not followed out of the workspace.
		for _, ref := range lang.ExtractIncludes(id, text, assembler) {
			r.unsure = r.unsure || filepath.IsAbs(ref.Target)
		}
		for _, ref := range lang.ExtractIncbins(id, text, assembler) {
			found := false
			switch {
			case filepath.IsAbs(ref.Target):
				found = stamp(ref.Target)
			case root != "":
				for _, p := range lang.SearchPaths(r.plan.DocID, dirs, ref.Target) {
					found = stamp(filepath.Join(root, filepath.FromSlash(p))) || found
				}
			}
			r.unsure = r.unsure || !found
		}
	}
	scan(r.plan.DocID, r.plan.Req.Source)
	for _, inc := range r.included {
		// Empty text of a file that is not: past what readIncludes reads.
		if inc.Text == "" {
			st, err := os.Stat(filepath.Join(root, filepath.FromSlash(inc.DocID)))
			r.unsure = r.unsure || err != nil || st.Size() > 0
		}
		scan(inc.DocID, inc.Text)
	}
}

// stampFile stamps the regular file at path, reading at most limit bytes of it.
// Nothing else is opened: a device can act on that, and a FIFO would block. The
// stamped size is the number of bytes read.
func stampFile(ctx context.Context, path string, limit int64) (incbinStamp, error) {
	var none incbinStamp
	regular := func(st fs.FileInfo, err error) (fs.FileInfo, error) {
		if err == nil && (!st.Mode().IsRegular() || st.Size() > limit) {
			err = fmt.Errorf("%s: cannot compare", path)
		}
		return st, err
	}
	if _, err := regular(os.Stat(path)); err != nil {
		return none, err
	}
	// Not blocking, and checked again: path can have been replaced since.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return none, err
	}
	defer func() { _ = f.Close() }()
	st, err := regular(f.Stat())
	if err != nil {
		return none, err
	}
	var h maphash.Hash
	h.SetSeed(incbinSeed)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return none, err
		}
		n, err := io.CopyN(&h, f, 1<<20)
		size += n
		// A file can grow, and some report no size.
		if size > limit {
			return none, fmt.Errorf("%s: cannot compare", path)
		}
		if errors.Is(err, io.EOF) {
			return incbinStamp{fileStamp{size, st.ModTime().UnixNano()}, h.Sum64()}, nil
		}
		if err != nil {
			return none, err
		}
	}
}

// recordRun records one run of br's program into its build directory and
// returns the trace. ok is false when there is nothing to replay: it has then
// ended cs, removed the build and reported why. timeout 0 means no limit.
func (c *Controller) recordRun(gen uint64, rrPath string, br *toolchain.BuildResult, plan buildPlan, cs *consoleSession, timeout time.Duration) (traceDir string, ok bool) {
	discard := func() {
		c.endConsole(cs) // first, so rr's own message is logged above ours
		_ = br.Cleanup()
	}
	traceDir = filepath.Join(br.WorkDir, toolchain.ReplayTraceDir)
	ctx, cancel := context.WithCancel(c.baseCtx)
	defer cancel()

	// Published only while current: a Stop before this has no cancel to call.
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		discard()
		c.AppendLog("[rr] recording stopped")
		return "", false
	}
	c.console = cs
	c.runCancel = cancel
	c.statusKind = statusWarn
	c.statusText = "Recording (rr)…"
	c.mu.Unlock()
	c.notify()

	args := append([]string{"record", "-o", traceDir, br.BinaryPath}, plan.Args...)
	res, err := toolchain.RunConsole(ctx, rrPath, args, plan.WorkDir, cs.slave, toolchain.RunLimit{Wall: timeout})

	c.mu.Lock()
	c.console = nil
	c.runCancel = nil
	stopped := ctx.Err() != nil || c.closed || c.debugGen != gen
	c.mu.Unlock()

	fail := func(status, msg string) (string, bool) {
		discard()
		c.setDebugStatus(gen, statusErr, status)
		c.AppendLog(msg)
		return "", false
	}
	switch {
	case stopped:
		discard()
		c.AppendLog("[rr] recording stopped")
		return "", false
	case err != nil:
		return fail("Recording failed", "[rr] "+err.Error())
	case res.TimedOut:
		return fail("Recording timed out", fmt.Sprintf("[rr] recording killed after %v (toolchain.run_timeout_sec; 0 = no limit)", timeout))
	}
	if _, err := os.Stat(filepath.Join(traceDir, "version")); err != nil {
		return fail("Recording failed", "[rr] rr did not produce a recording (its message is above)")
	}

	// rr exits with the program's code, or dies of the program's signal.
	if res.ExitCode < 0 {
		c.AppendLog("[rr] recorded a run ended by a signal; replaying")
	} else {
		c.AppendLog(fmt.Sprintf("[rr] recorded exit code = %d; replaying", res.ExitCode))
	}
	c.setDebugStatus(gen, statusWarn, "Starting debugger...")
	return traceDir, true
}

// setDebugStatus is setStatus for debug session gen: once a Stop or a newer
// action superseded it, the status is theirs.
func (c *Controller) setDebugStatus(gen uint64, kind, msg string) {
	c.mu.Lock()
	if c.closed || c.debugGen != gen {
		c.mu.Unlock()
		return
	}
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}
