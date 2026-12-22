package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"asm-ide/internal/headless"
)

// modeFlags select a windowless mode; every other flag configures one.
var modeFlags = []string{"doctor", "headless"}

// runCLI handles the windowless modes. handled is false when args ask for the
// window; path is then the file or folder to open.
func runCLI(args []string, deps headless.Deps, stdout, stderr io.Writer) (code int, handled bool, path string) {
	fs := flag.NewFlagSet("asm-ide", flag.ContinueOnError)
	fs.SetOutput(stderr)
	doctor := fs.Bool("doctor", false, "report toolchain binaries and exit")
	fs.Bool("headless", false, "debug FILE without a window and print a snapshot")
	assembler := fs.String("assembler", "", "gas or nasm (default: by file extension)")
	breaks := fs.String("break", "", "comma-separated breakpoint `lines`")
	steps := fs.Int("steps", 0, "single instructions to step")
	untilExit := fs.Bool("until-exit", false, "run to the entry of exit")
	stdinPath := fs.String("stdin", "", "`file` fed to the program")
	memExpr := fs.String("mem", "", "memory `expression` to dump")
	memLen := fs.Int("mem-len", 0, "bytes of memory to dump (default 128)")
	format := fs.String("format", "json", "json or text")
	timeout := fs.Int("timeout", 0, "`seconds` for the whole run (default 10)")

	fail := func(msg string, a ...any) (int, bool, string) {
		_, _ = fmt.Fprintf(stderr, "asm-ide: "+msg+"\n", a...)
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
		if slices.Contains(modeFlags, f.Name) {
			modes = append(modes, "--"+f.Name)
		} else {
			options = append(options, "--"+f.Name)
		}
	})
	switch {
	case len(modes) > 1:
		return fail("choose one of %s", strings.Join(modes, " and "))
	case fs.NArg() > 1:
		return fail("unexpected argument %q: flags go before the file", fs.Arg(1))
	case len(modes) == 0 && len(options) > 0:
		return fail("%s needs a mode such as --headless", strings.Join(options, ", "))
	case len(modes) == 0:
		return 0, false, fs.Arg(0)
	case *doctor:
		return runDoctor(stdout), true, ""
	}

	if fs.Arg(0) == "" {
		return fail("%s needs a source file", modes[0])
	}
	if *timeout < 0 {
		return fail("--timeout must not be negative")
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
	return headless.RunSnapshot(context.Background(), opts, deps, stdout, stderr), true, ""
}
