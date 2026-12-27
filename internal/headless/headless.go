// Package headless runs the IDE's build and debug machinery without a window.
//
// Snapshots drive app.Controller through its public API only, so they exercise
// the same code the window does. Grading, size reports and disassembly call
// internal/toolchain directly. The package contains no UI imports, and the
// concrete toolchain backends and debugger engine are passed in by
// cmd/ayra-ide.
package headless

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// Deps are the concrete backends, wired by cmd/ayra-ide.
type Deps struct {
	Backends []toolchain.Backend
	Engine   debug.Engine
}

// Process exit codes shared by the command line modes.
const (
	exitOK     = 0
	exitFailed = 1 // the program, build or a testcase failed
	exitUsage  = 2 // usage or I/O error
)

func (d Deps) has(kind toolchain.Kind) bool {
	for _, b := range d.Backends {
		if b != nil && b.Kind() == kind && b.Available() {
			return true
		}
	}
	return false
}

// kindFor returns the assembler to use for path: asm when set, else by
// extension.
func kindFor(path, asm string) toolchain.Kind {
	if asm != "" {
		return toolchain.Kind(asm)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".asm", ".nasm":
		return toolchain.KindNASM
	}
	return toolchain.KindGAS
}

// session is a controller whose redraw callback wakes waitFor.
type session struct {
	ctrl *app.Controller
	wake chan struct{}
}

func newSession(deps Deps) session {
	wake := make(chan struct{}, 1)
	cfg := config.DefaultConfig()
	cfg.Debug.Annotations = false // a submission's comments must not stop a graded run
	ctrl := app.NewController(cfg, "", "", deps.Backends, deps.Engine, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	return session{ctrl: ctrl, wake: wake}
}

// checkMemLen accepts 0 for the default length.
func checkMemLen(n int) error {
	if n < 0 || n > app.MaxMemoryLen {
		return fmt.Errorf("mem-len must be 1 to %d, not %d", app.MaxMemoryLen, n)
	}
	return nil
}

func usage(stderr io.Writer, format string, args ...any) int {
	_, _ = fmt.Fprintf(stderr, "ayra-ide: "+format+"\n", args...)
	return exitUsage
}

// sourceFile returns the cleaned absolute form of path, which must name a
// readable regular file.
func sourceFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("no source file given")
	}
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	return abs, f.Close()
}

// buildTimeout bounds one assemble-and-link outside the debugger.
const buildTimeout = 10 * time.Second

func withDefault(ctx context.Context, d, fallback time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		d = fallback
	}
	return context.WithTimeout(ctx, d)
}
