package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const defaultCaseTimeout = 5 * time.Second

// GradeOptions describes one batch grading run.
type GradeOptions struct {
	ProgramsDir string
	TestsDir    string
	Assembler   string        // "" = by extension, per file
	Dump        bool          // add the final debugger state to every case
	MemExpr     string        // memory section of the dump; "" = none
	MemLen      int           // 0 = 128
	Format      string        // "json" (default) or "text"
	Timeout     time.Duration // per testcase; 0 = 5s
}

// GradeReport is the outcome of grading every program in a directory.
type GradeReport struct {
	Schema         int            `json:"schema"`
	Programs       []ProgramGrade `json:"programs"`
	PassedPrograms int            `json:"passed_programs"`
	TotalPrograms  int            `json:"total_programs"`
}

// ProgramGrade is one program's build result and testcase verdicts.
type ProgramGrade struct {
	File      string      `json:"file"`
	Assembler string      `json:"assembler"`
	BuildOK   bool        `json:"build_ok"`
	BuildLog  string      `json:"build_log,omitempty"`
	Passed    int         `json:"passed"`
	Total     int         `json:"total"`
	Cases     []CaseGrade `json:"cases"`
}

// CaseGrade is one testcase verdict, with the final state when dumped.
type CaseGrade struct {
	Name       string                `json:"name"`
	Pass       bool                  `json:"pass"`
	ExitCode   int                   `json:"exit_code"`
	WantExit   int                   `json:"want_exit"`
	TimedOut   bool                  `json:"timed_out,omitempty"`
	Truncated  bool                  `json:"truncated,omitempty"`
	Diff       string                `json:"diff,omitempty"`
	DurationMS int64                 `json:"duration_ms"`
	Final      *app.HeadlessSnapshot `json:"final,omitempty"` // Dump only
	FinalError string                `json:"final_error,omitempty"`

	finalText string // Final rendered for the text report
}

func (p ProgramGrade) passed() bool { return p.BuildOK && p.Passed == p.Total }

// RunGrade builds every program in ProgramsDir, runs every testcase against
// each, writes one report to stdout, and returns the process exit code.
func RunGrade(ctx context.Context, opts GradeOptions, deps Deps, stdout, stderr io.Writer) int {
	if opts.Format != "" && opts.Format != "json" && opts.Format != "text" {
		return usage(stderr, "format must be json or text, not %q", opts.Format)
	}
	if err := checkMemLen(opts.MemLen); err != nil {
		return usage(stderr, "%v", err)
	}
	if opts.ProgramsDir == "" {
		return usage(stderr, "no programs directory given")
	}
	dir, err := filepath.Abs(filepath.Clean(opts.ProgramsDir))
	if err != nil {
		return usage(stderr, "%v", err)
	}
	programs, err := findPrograms(dir, stderr)
	if err != nil {
		return usage(stderr, "%v", err)
	}
	if len(programs) == 0 {
		return usage(stderr, "no assembly programs in %s", opts.ProgramsDir)
	}
	if project := projectOf(filepath.Join(dir, programs[0])); project.Machine != "" {
		return usage(stderr, "%s", app.MachineRefusal("--grade", project.Machine))
	}
	if opts.TestsDir == "" {
		return usage(stderr, "no tests directory given")
	}
	// The user named this directory, so its symlinks may lead anywhere.
	cases, err := toolchain.LoadTestcases(os.DirFS(filepath.Clean(opts.TestsDir)), ".")
	if err != nil {
		return usage(stderr, "%s: %v", opts.TestsDir, err)
	}
	if len(cases) == 0 {
		return usage(stderr, "no testcases (*.out) in %s", opts.TestsDir)
	}
	for _, name := range programs {
		if kind := kindFor(name, opts.Assembler); !deps.has(kind) {
			return usage(stderr, "assembler %q is not available", kind)
		}
	}
	if opts.Dump && (deps.Engine == nil || !deps.Engine.Available()) {
		return usage(stderr, "debugger is not available")
	}

	report := GradeReport{Schema: app.HeadlessSchema, TotalPrograms: len(programs)}
	for _, name := range programs {
		p := gradeProgram(ctx, opts, deps, dir, name, cases)
		if ctx.Err() != nil {
			return usage(stderr, "%v", ctx.Err())
		}
		if p.passed() {
			report.PassedPrograms++
		}
		report.Programs = append(report.Programs, p)
	}

	if opts.Format == "text" {
		_, err = io.WriteString(stdout, formatGrades(report))
	} else {
		err = writeJSON(stdout, report)
	}
	switch {
	case err != nil:
		return usage(stderr, "write report: %v", err)
	case report.PassedPrograms != report.TotalPrograms:
		return exitFailed
	}
	return exitOK
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// findPrograms lists the assembly files directly in dir, sorted by name. A
// directory or device named like one is reported on stderr. A broken symlink is
// listed, so it is graded as a build failure instead of disappearing.
func findPrograms(dir string, stderr io.Writer) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !slices.Contains([]string{".s", ".asm", ".nasm"}, strings.ToLower(filepath.Ext(e.Name()))) {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && !info.Mode().IsRegular() {
			_, _ = fmt.Fprintf(stderr, "ayra-ide: skipped %s: not a regular file\n", e.Name())
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

func gradeProgram(ctx context.Context, opts GradeOptions, deps Deps, dir, name string, cases []toolchain.Testcase) ProgramGrade {
	kind := kindFor(name, opts.Assembler)
	p := ProgramGrade{File: name, Assembler: string(kind), Total: len(cases), Cases: []CaseGrade{}}
	path := filepath.Join(dir, name)

	br, err := build(ctx, deps, kind, toolchain.BuildRequest{SourcePath: path, WorkDir: dir})
	if br != nil {
		defer func() { _ = br.Cleanup() }()
	}
	if err != nil {
		if br != nil {
			p.BuildLog = br.BuildLog
		}
		if p.BuildLog == "" {
			p.BuildLog = err.Error()
		}
		return p
	}
	p.BuildOK = true

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultCaseTimeout
	}
	for _, tc := range cases {
		res, err := toolchain.RunTestcase(ctx, br.BinaryPath, nil, tc, dir, timeout)
		if ctx.Err() != nil {
			return p
		}
		if err != nil {
			res = toolchain.TestResult{Name: tc.Name, ExitCode: -1, WantExit: tc.WantExit, Diff: err.Error()}
		}
		c := CaseGrade{
			Name:       res.Name,
			Pass:       res.Pass,
			ExitCode:   res.ExitCode,
			WantExit:   res.WantExit,
			TimedOut:   res.TimedOut,
			Truncated:  res.Truncated,
			Diff:       res.Diff,
			DurationMS: res.Duration.Milliseconds(),
		}
		if opts.Dump {
			snap, err := capture(ctx, SnapshotOptions{
				Path:      path,
				Assembler: string(kind),
				UntilExit: true,
				Stdin:     tc.Stdin,
				MemExpr:   opts.MemExpr,
				MemLen:    opts.MemLen,
				Timeout:   timeout,
			}, deps)
			if ctx.Err() != nil {
				return p
			}
			if err != nil {
				c.FinalError = err.Error()
			} else {
				final := app.NewHeadlessSnapshot(snap)
				c.Final, c.finalText = &final, app.FormatHeadlessText(snap)
			}
		}
		if c.Pass {
			p.Passed++
		}
		p.Cases = append(p.Cases, c)
	}
	return p
}

// build assembles and links req with the backend for kind.
func build(ctx context.Context, deps Deps, kind toolchain.Kind, req toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	i := slices.IndexFunc(deps.Backends, func(b toolchain.Backend) bool { return b != nil && b.Kind() == kind })
	if i < 0 {
		return nil, fmt.Errorf("assembler %q is not available", kind)
	}
	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	return deps.Backends[i].Build(ctx, req)
}

func formatGrades(r GradeReport) string {
	var b strings.Builder
	for _, p := range r.Programs {
		if !p.BuildOK {
			fmt.Fprintf(&b, "%s  BUILD FAILED\n", p.File)
			for line := range strings.Lines(p.BuildLog) {
				fmt.Fprintf(&b, "  %s\n", strings.TrimSuffix(line, "\n"))
			}
			continue
		}
		verdict := "FAIL"
		if p.passed() {
			verdict = "PASS"
		}
		fmt.Fprintf(&b, "%s  %d/%d  %s\n", p.File, p.Passed, p.Total, verdict)
		for _, c := range p.Cases {
			if c.Pass {
				fmt.Fprintf(&b, "  PASS %s (%d ms)\n", c.Name, c.DurationMS)
			} else {
				fmt.Fprintf(&b, "  FAIL %s: %s\n", c.Name, c.Diff)
			}
			dump := c.finalText
			if c.FinalError != "" {
				dump = "no final state: " + c.FinalError
			}
			for line := range strings.Lines(dump) {
				fmt.Fprintf(&b, "    %s\n", strings.TrimSuffix(line, "\n"))
			}
		}
	}
	fmt.Fprintf(&b, "%d/%d programs passed\n", r.PassedPrograms, r.TotalPrograms)
	return b.String()
}
