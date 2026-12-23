package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
)

// Analysis is the binary shown in the static disassembly. Its pointers are
// immutable and shared by every snapshot.
type Analysis struct {
	Name    string // file name for an opened binary, the document's name for a build
	Path    string // file to read; a private copy for a build
	Opened  bool   // opened by the user, not built here
	Info    *toolchain.ELFInfo
	Listing *toolchain.Disassembly
	Busy    bool
	Err     string // last failure; an earlier Listing stays available
	Seq     uint64 // +1 when Listing changes
}

// analysisTarget is a file that can be analyzed.
type analysisTarget struct {
	name, path string
	syntax     string // used until the user chooses one
}

type analysisKey struct {
	path        string
	size, mtime int64
	opts        toolchain.DisasmOptions
}

type analysisEntry struct {
	key     analysisKey
	info    *toolchain.ELFInfo
	listing *toolchain.Disassembly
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
	cancel    context.CancelFunc // cancels the load under way
	gen       uint64             // discards the results of earlier loads
	maxOutput int64              // toolchain.DisasmOptions.MaxOutput
}

// buildCopy is a built binary saved before its build directory is deleted.
type buildCopy struct {
	path, syntax string
	err          error
}

// OpenBinary shows the static disassembly of the ELF file at path, which stays
// shown until CloseBinary whatever is built meanwhile. The file is only read.
// It loads in the background; a file that cannot be analyzed sets Analysis.Err.
// Blank paths and calls after Close are ignored.
func (c *Controller) OpenBinary(path string) {
	if strings.TrimSpace(path) == "" {
		return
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
	c.an.cache = nil
	seq := c.an.view.Seq
	if c.an.view.Listing != nil {
		seq++
	}
	c.an.view = Analysis{Name: t.name, Path: t.path, Opened: opened, Seq: seq}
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
		c.an.dir, err = os.MkdirTemp("", "asm-ide-analysis-*")
	}
	dir := c.an.dir
	c.mu.Unlock()

	b := &buildCopy{syntax: "att", err: err}
	if b.err == nil {
		b.path, b.err = copyToDir(dir, br.BinaryPath)
	}
	if lang.DetectSyntaxFlavor(debugSyntaxSource(plan.Req.Source, br.SourcePath), string(br.Assembler)) == lang.SyntaxIntel {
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
		if !c.an.view.Opened {
			c.an.view.Err = printable(b.err.Error())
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
	c.an.view.Name, c.an.view.Path = c.an.build.name, b.path
	c.loadAnalysisLocked()
}

// loadAnalysisLocked loads the shown target in the background, replacing any
// load under way.
func (c *Controller) loadAnalysisLocked() {
	t := c.an.build
	if c.an.view.Opened {
		t = c.an.opened
	}
	if c.an.cancel != nil {
		c.an.cancel()
	}
	ctx, cancel := context.WithCancel(c.baseCtx)
	c.an.cancel = cancel
	c.an.gen++
	gen := c.an.gen
	opts := toolchain.DisasmOptions{Syntax: cmp.Or(c.analysisSyntax, t.syntax), MaxOutput: c.an.maxOutput}
	c.an.view.Busy, c.an.view.Err = true, ""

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
			view.Err = printable(err.Error())
			if view.Opened {
				c.appendLogLocked(fmt.Sprintf("[binary] %s: %s", view.Name, view.Err))
			}
		} else {
			if view.Listing != e.listing {
				view.Seq++
			}
			view.Info, view.Listing = e.info, e.listing
			// Most recent first: the listing shown and the one before it.
			c.an.cache = slices.DeleteFunc(c.an.cache, func(old analysisEntry) bool { return old.key == e.key })
			c.an.cache = slices.Insert(c.an.cache, 0, e)
			c.an.cache = c.an.cache[:min(len(c.an.cache), 2)]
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
