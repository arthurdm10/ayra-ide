// Command asm-ide launches the native x86-64 Assembly IDE built with Go and Gio.
package main

import (
	"fmt"
	"log"
	"os"
	"strings"

	ideapp "asm-ide/internal/app"
	"asm-ide/internal/config"
	"asm-ide/internal/debug"
	"asm-ide/internal/toolchain"
	"asm-ide/internal/ui/panels"
	uitheme "asm-ide/internal/ui/theme"
	"asm-ide/internal/workspace"

	gioapp "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
)

func main() {
	go func() {
		win := new(gioapp.Window)
		win.Option(
			gioapp.Title("ASM-IDE — x86-64"),
			gioapp.Size(unit.Dp(1280), unit.Dp(800)),
			gioapp.MinSize(unit.Dp(860), unit.Dp(540)),
		)
		if err := run(win); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	gioapp.Main()
}

func run(win *gioapp.Window) error {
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

	fonts := uitheme.NewFontRegistry()
	ctrl := ideapp.NewController(
		cfg,
		cfgPath,
		themesDir,
		toolchain.NewLinuxBackends(),
		debug.NewGDBEngine(),
		win.Invalidate,
	)
	defer ctrl.Close()

	if len(startupLogs) > 0 {
		ctrl.AppendLog(startupLogs...)
	}

	if sessionPath, sessErr := workspace.DefaultSessionPath(); sessErr != nil {
		ctrl.AppendLog(fmt.Sprintf("[workspace] could not resolve session path: %v", sessErr))
	} else {
		ctrl.SetSessionPath(sessionPath)
	}
	if len(os.Args) > 1 && strings.TrimSpace(os.Args[1]) != "" {
		ctrl.OpenPath(os.Args[1])
	} else {
		ctrl.RestoreSession()
	}

	fonts.DiscoverAsync(win.Invalidate)
	shell := panels.NewShell(ctrl, fonts)
	defer shell.Close()
	shell.OnQuit = func() { win.Perform(system.ActionClose) }

	var ops op.Ops
	for {
		switch e := win.Event().(type) {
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
			shell.Layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}
