package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/headless"
)

// modeFlags maps each windowless mode to the flags that configure it.
var modeFlags = map[string][]string{
	"doctor":   nil,
	"headless": {"assembler", "break", "steps", "until-exit", "stdin", "mem", "mem-len", "format", "timeout"},
	"grade":    {"assembler", "tests", "dump", "mem", "mem-len", "format", "timeout"},
	"size":     {"assembler", "format"},
	"disasm":   {"assembler", "syntax", "symbol", "format"},
}

// runCLI handles the windowless modes. handled is false when args ask for the
// window; path is then the file or folder to open.
func runCLI(args []string, deps headless.Deps, stdout, stderr io.Writer) (code int, handled bool, path string) {
	fs := flag.NewFlagSet("ayra-ide", flag.ContinueOnError)
	fs.SetOutput(stderr)
	doctor := fs.Bool("doctor", false, "report toolchain binaries and exit")
	fs.Bool("headless", false, "debug FILE without a window and print a snapshot")
	size := fs.Bool("size", false, "report the section and symbol sizes of FILE")
	disasm := fs.Bool("disasm", false, "disassemble FILE, an ELF binary or a source to build")
	syntax := fs.String("syntax", "intel", "intel or att")
	symbol := fs.String("symbol", "", "disassemble only from symbol `name` to the next")
	grade := fs.Bool("grade", false, "run every program in DIR against the --tests cases")
	tests := fs.String("tests", "", "testcase `directory` for --grade")
	dump := fs.Bool("dump", false, "add each case's final registers and memory to the grade report")
	assembler := fs.String("assembler", "", "gas, nasm or clang (default: by file extension; --headless first follows .ayra.json)")
	breaks := fs.String("break", "", "comma-separated breakpoint `lines`")
	steps := fs.Int("steps", 0, "single instructions to step")
	untilExit := fs.Bool("until-exit", false, "run to the entry of exit")
	stdinPath := fs.String("stdin", "", "`file` fed to the program")
	memExpr := fs.String("mem", "", "memory `expression` to dump")
	memLen := fs.Int("mem-len", 0, "bytes of memory to dump (default 128)")
	format := fs.String("format", "json", "json or text")
	timeout := fs.Int("timeout", 0, "`seconds` for the whole run (default 10), or per testcase (default 5)")

	fail := func(msg string, a ...any) (int, bool, string) {
		_, _ = fmt.Fprintf(stderr, "ayra-ide: "+msg+"\n", a...)
		return 2, true, ""
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true, ""
		}
		return 2, true, ""
	}
	var modes, options []string
	fs.Visit(func(f *flag.Flag) {
		if _, isMode := modeFlags[f.Name]; isMode {
			if f.Value.String() == "true" {
				modes = append(modes, "--"+f.Name)
			}
		} else {
			options = append(options, f.Name)
		}
	})
	switch {
	case len(modes) > 1:
		return fail("choose one of %s", strings.Join(modes, " and "))
	case fs.NArg() > 1:
		return fail("unexpected argument %q: flags go before the file", fs.Arg(1))
	case len(modes) == 0 && len(options) > 0:
		return fail("--%s needs a mode such as --headless", options[0])
	case len(modes) == 0:
		return 0, false, fs.Arg(0)
	}

	for _, name := range options {
		if !slices.Contains(modeFlags[strings.TrimPrefix(modes[0], "--")], name) {
			return fail("--%s does not apply to %s", name, modes[0])
		}
	}
	if *doctor {
		if fs.NArg() > 0 {
			return fail("unexpected argument %q for --doctor", fs.Arg(0))
		}
		return runDoctor(stdout), true, ""
	}
	if fs.Arg(0) == "" {
		return fail("%s needs a source file or directory", modes[0])
	}
	if *timeout < 0 {
		return fail("--timeout must not be negative")
	}
	if *memLen < 0 || *memLen > app.MaxMemoryLen {
		return fail("--mem-len must be 1 to %d", app.MaxMemoryLen)
	}

	// Cancelling lets each mode kill its program and remove its build
	// directory. A second signal ends the process at once.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)

	if *size {
		return headless.RunSize(ctx, headless.SizeOptions{
			Path:      fs.Arg(0),
			Assembler: *assembler,
			Format:    *format,
		}, deps, stdout, stderr), true, ""
	}
	if *disasm {
		return headless.RunDisasm(ctx, headless.DisasmOptions{
			Path:      fs.Arg(0),
			Assembler: *assembler,
			Syntax:    *syntax,
			Symbol:    *symbol,
			Format:    *format,
		}, deps, stdout, stderr), true, ""
	}
	if *grade {
		if *tests == "" {
			return fail("--grade needs --tests DIR")
		}
		if !*dump && (slices.Contains(options, "mem") || slices.Contains(options, "mem-len")) {
			return fail("--mem and --mem-len need --dump in --grade")
		}
		return headless.RunGrade(ctx, headless.GradeOptions{
			ProgramsDir: fs.Arg(0),
			TestsDir:    *tests,
			Assembler:   *assembler,
			Dump:        *dump,
			MemExpr:     *memExpr,
			MemLen:      *memLen,
			Format:      *format,
			Timeout:     time.Duration(*timeout) * time.Second,
		}, deps, stdout, stderr), true, ""
	}
	opts := headless.SnapshotOptions{
		Path:      fs.Arg(0),
		Assembler: *assembler,
		Steps:     *steps,
		UntilExit: *untilExit,
		MemExpr:   *memExpr,
		MemLen:    *memLen,
		Format:    *format,
		Timeout:   time.Duration(*timeout) * time.Second,
	}
	if *breaks != "" {
		for field := range strings.SplitSeq(*breaks, ",") {
			line, err := strconv.Atoi(strings.TrimSpace(field))
			if err != nil {
				return fail("--break: %q is not a line number", field)
			}
			opts.Breaks = append(opts.Breaks, line)
		}
	}
	if *stdinPath != "" {
		data, err := os.ReadFile(*stdinPath)
		if err != nil {
			return fail("--stdin: %v", err)
		}
		opts.Stdin = data
	}
	return headless.RunSnapshot(ctx, opts, deps, stdout, stderr), true, ""
}
