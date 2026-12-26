package headless

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// SizeOptions describes one size report.
type SizeOptions struct {
	Path      string // assembly source file
	Assembler string // "gas", "nasm", "clang", or "" to choose by extension
	Format    string // "json" (default) or "text"
}

// RunSize builds Path, writes its size report to stdout, and returns the
// process exit code.
func RunSize(ctx context.Context, opts SizeOptions, deps Deps, stdout, stderr io.Writer) int {
	path, err := sourceFile(opts.Path)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	if opts.Format != "" && opts.Format != "json" && opts.Format != "text" {
		return usage(stderr, "format must be json or text, not %q", opts.Format)
	}
	kind := kindFor(path, opts.Assembler)
	if !deps.has(kind) {
		return usage(stderr, "assembler %q is not available", kind)
	}

	br, err := build(ctx, deps, kind, toolchain.BuildRequest{SourcePath: path, WorkDir: filepath.Dir(path)})
	if br != nil {
		defer func() { _ = br.Cleanup() }()
	}
	if err != nil {
		log := err.Error()
		if br != nil && br.BuildLog != "" {
			log = br.BuildLog
		}
		_, _ = fmt.Fprintln(stderr, log)
		return exitFailed
	}
	report, err := toolchain.AnalyzeSizes(br.BinaryPath)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	if opts.Format == "text" {
		_, err = io.WriteString(stdout, toolchain.FormatSizeReport(report))
	} else {
		err = writeJSON(stdout, report)
	}
	if err != nil {
		return usage(stderr, "write report: %v", err)
	}
	return exitOK
}
