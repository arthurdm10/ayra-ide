// Command ayra-ide launches the native x86-64 Assembly IDE built with Go and Gio.
// With a mode flag such as --headless, --grade, --size, --disasm or --doctor it
// does that job on the command line instead, without a window. It wires the
// concrete toolchain backends and debugger engine for both.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/ai"
	ideapp "github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/headless"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/panels"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"
	"github.com/arthurdm10/ayra-ide/internal/workspace"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
)

func main() {
	policy := takeAIPolicy() // first: nothing may start a process before it
	deps := headless.Deps{Backends: toolchain.NewLinuxBackends(), Engine: debug.NewGDBEngine()}
	code, handled, initialPath := runCLI(os.Args[1:], deps, os.Stdout, os.Stderr)
	if handled {
		os.Exit(code)
	}

	go func() {
		win := new(gioapp.Window)
		win.Option(
			gioapp.Title("Ayra IDE — x86-64"),
			gioapp.Size(unit.Dp(1280), unit.Dp(800)),
			gioapp.MinSize(unit.Dp(860), unit.Dp(540)),
		)
		if err := run(win, initialPath, deps, policy); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	gioapp.Main()
}

// takeAIPolicy reads the AI Explain policy and removes the API key from the
// environment, so that no assembler, debugger or program of the user inherits it.
func takeAIPolicy() ai.Policy {
	policy := ai.EnvPolicy(os.Getenv)
	_ = os.Unsetenv("AYRA_AI_API_KEY") // fails only for an invalid name
	return policy
}

// closeOnSignal runs closeIDE on the first SIGINT, SIGHUP or SIGTERM and exits with 128
// plus the signal's number. Without it an AI CLI would live on: it has its own
// process group, which the terminal's Ctrl-C does not reach. A second signal
// ends the process at once.
func closeOnSignal(closeIDE func(), exit func(code int)) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM)
	// A script's background job ignores Ctrl-C, and nohup the closed terminal.
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			signal.Notify(sigs, sig)
		}
	}
	go func() {
		sig := <-sigs
		signal.Stop(sigs)
		closeIDE()
		code := 128
		if s, ok := sig.(syscall.Signal); ok {
			code += int(s)
		}
		exit(code)
	}()
}

// runDoctor prints one line per toolchain binary and returns the process exit
// code: 1 when any binary is missing or broken, 0 otherwise. A warn and an
// optional tool that is not installed are not failures.
func runDoctor(w io.Writer) int {
	code := 0
	for _, st := range toolchain.Doctor(context.Background()) {
		if st.Err != nil {
			if st.OptionalFor != "" && st.Path == "" {
				_, _ = fmt.Fprintf(w, "opt     %s  not installed (needed only for %s)\n", st.Name, st.OptionalFor)
				continue
			}
			code = 1
			if st.Path != "" { // found, but its version command failed
				_, _ = fmt.Fprintf(w, "BROKEN  %s  %s: %v\n", st.Name, st.Path, st.Err)
				continue
			}
			pkg := st.Name
			if pkg == "objdump" {
				pkg = "binutils"
			}
			_, _ = fmt.Fprintf(w, "MISSING %s  install %s and make sure it is on PATH\n", st.Name, pkg)
			continue
		}
		_, _ = fmt.Fprintf(w, "%-4s %-7s %s  %s\n", toolchain.StatusWord(st), st.Name, st.Path, st.Version)
	}
	return code
}

func run(win *gioapp.Window, initialPath string, deps headless.Deps, policy ai.Policy) error {
	cfgPath, themesDir, pathErr := config.DefaultPaths()

	cfg := config.DefaultConfig()
	var startupLogs []string
	if pathErr != nil {
		startupLogs = append(startupLogs, fmt.Sprintf("[config] could not resolve config paths: %v", pathErr))
	} else {
		loaded, warnings, loadErr := config.Load(cfgPath)
		cfg = loaded
		for _, w := range warnings {
			startupLogs = append(startupLogs, "[config] "+w)
		}
		if loadErr != nil {
			startupLogs = append(startupLogs, fmt.Sprintf("[config] failed to read config: %v", loadErr))
		}
	}

	redraw := &redrawer{invalidate: win.Invalidate}
	fonts := uitheme.NewFontRegistry()
	ctrl := ideapp.NewController(
		cfg,
		cfgPath,
		themesDir,
		deps.Backends,
		deps.Engine,
		redraw.Request,
	)
	defer ctrl.Close()
	closeOnSignal(ctrl.Close, os.Exit)
	ctrl.SetAIPolicy(policy)
	ctrl.EnableBuildAnalysis()
	ctrl.SetVSCodeEditors(config.DefaultVSCodeEditors())

	if len(startupLogs) > 0 {
		ctrl.AppendLog(startupLogs...)
	}

	if sessionPath, sessErr := workspace.DefaultSessionPath(); sessErr != nil {
		ctrl.AppendLog(fmt.Sprintf("[workspace] could not resolve session path: %v", sessErr))
	} else {
		ctrl.SetSessionPath(sessionPath)
		cfgDir := filepath.Dir(sessionPath)
		ctrl.SetTutorialPaths(filepath.Join(cfgDir, "lessons"), filepath.Join(cfgDir, "tutorials_progress.json"))
	}
	if strings.TrimSpace(initialPath) != "" {
		ctrl.OpenPath(initialPath)
	} else {
		ctrl.RestoreSession()
	}
	ctrl.WatchDisk(2 * time.Second)

	fonts.DiscoverAsync(redraw.Request)
	shell := panels.NewShell(ctrl, fonts)
	defer shell.Close()
	shell.OnQuit = func() { win.Perform(system.ActionClose) }

	var ops op.Ops
	var iconSetter windowIconSetter
	for {
		switch e := win.Event().(type) {
		case gioapp.ViewEvent:
			iconSetter.apply(e)
		case *gioapp.ClosingEvent:
			// Keep the window open while tabs have unsaved edits; the shell
			// asks Save / Discard / Cancel and calls OnQuit once confirmed.
			if !ctrl.RequestQuit() {
				e.Abort()
			}
		case gioapp.DestroyEvent:
			return e.Err
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			redraw.BeginFrame(gtx)
			shell.Layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}
