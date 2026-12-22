package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Testcase is one fixture: what the program reads and what it must produce.
type Testcase struct {
	Name       string // file name without extension
	Stdin      []byte // NAME.in; empty when the file is absent
	WantStdout []byte // NAME.out
	WantExit   int    // NAME.exit; 0 when the file is absent
}

// TestResult is the verdict of one testcase run.
type TestResult struct {
	Name      string
	Pass      bool
	ExitCode  int
	WantExit  int
	TimedOut  bool
	Truncated bool
	Diff      string // "" when Pass
	Duration  time.Duration
}

// LoadTestcases reads every NAME.out in dir (not recursive), sorted by name.
// It fails when dir or a fixture cannot be read, or a NAME.exit is not an
// integer in 0..255.
func LoadTestcases(dir string) ([]Testcase, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("testcases: %w", err)
	}
	var cases []Testcase
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".out")
		if !ok || e.IsDir() {
			continue
		}
		read := func(ext string) ([]byte, error) {
			b, err := os.ReadFile(filepath.Join(dir, name+ext))
			if errors.Is(err, fs.ErrNotExist) && ext != ".out" {
				return nil, nil
			}
			return b, err
		}
		tc := Testcase{Name: name}
		if tc.WantStdout, err = read(".out"); err != nil {
			return nil, fmt.Errorf("testcases: %w", err)
		}
		if tc.Stdin, err = read(".in"); err != nil {
			return nil, fmt.Errorf("testcases: %w", err)
		}
		exit, err := read(".exit")
		if err != nil {
			return nil, fmt.Errorf("testcases: %w", err)
		}
		if exit != nil {
			n, err := strconv.ParseUint(strings.TrimSpace(string(exit)), 10, 8)
			if err != nil {
				return nil, fmt.Errorf("%s: exit code must be 0-255", filepath.Join(dir, name+".exit"))
			}
			tc.WantExit = int(n)
		}
		cases = append(cases, tc)
	}
	return cases, nil
}

// RunTestcase runs binaryPath once with args and tc's stdin and compares the
// result.
// A wrong, slow or crashing program is a failed TestResult; the error is for a
// binary that could not be run or a cancelled ctx.
func RunTestcase(ctx context.Context, binaryPath string, args []string, tc Testcase, workDir string, timeout time.Duration) (TestResult, error) {
	run, err := RunInput(ctx, binaryPath, args, workDir, tc.Stdin, timeout)
	if err != nil {
		return TestResult{}, err
	}
	res := TestResult{
		Name:      tc.Name,
		ExitCode:  run.ExitCode,
		WantExit:  tc.WantExit,
		TimedOut:  run.TimedOut,
		Truncated: run.Truncated,
		Duration:  run.Duration,
	}
	var diffs []string
	switch {
	case run.TimedOut:
		diffs = append(diffs, fmt.Sprintf("timed out after %s", timeout))
	default:
		if run.Truncated {
			diffs = append(diffs, "output exceeded 1 MiB")
		} else if d := DiffOutput(tc.WantStdout, []byte(run.Stdout)); d != "" {
			diffs = append(diffs, d)
		}
		if run.ExitCode != tc.WantExit {
			d := fmt.Sprintf("exit code: expected %d, got %d", tc.WantExit, run.ExitCode)
			if run.ExitCode == -1 {
				d += " (killed by a signal)"
			}
			diffs = append(diffs, d)
		}
	}
	res.Diff = strings.Join(diffs, "; ")
	res.Pass = res.Diff == ""
	return res, nil
}

const (
	diffLineMax = 200 // longest line DiffOutput quotes whole, in bytes
	diffBefore  = 40  // bytes kept before the difference in a longer one
)

// quoteNear quotes line, cutting a long one to diffLineMax bytes around offset
// at and marking each cut with "...".
func quoteNear(line []byte, at int) string {
	if len(line) <= diffLineMax {
		return strconv.Quote(string(line))
	}
	start := max(0, min(at-diffBefore, len(line)-diffLineMax))
	end := start + diffLineMax
	q := strconv.Quote(string(line[start:end]))
	if start > 0 {
		q = "..." + q
	}
	if end < len(line) {
		q += "..."
	}
	return q
}

// DiffOutput describes the first difference between want and got, or "". Long
// lines are cut to the text around the difference.
func DiffOutput(want, got []byte) string {
	if bytes.Equal(want, got) {
		return ""
	}
	if bytes.Equal(want, append(bytes.Clone(got), '\n')) && !bytes.HasSuffix(got, []byte("\n")) {
		return "stdout: missing final newline"
	}
	if bytes.Equal(got, append(bytes.Clone(want), '\n')) && !bytes.HasSuffix(want, []byte("\n")) {
		return "stdout: unexpected final newline"
	}
	for n := 1; ; n++ {
		w, wantRest, wantNL := bytes.Cut(want, []byte("\n"))
		g, gotRest, gotNL := bytes.Cut(got, []byte("\n"))
		wantEnd, gotEnd := len(want) == 0, len(got) == 0
		switch {
		case wantEnd:
			return fmt.Sprintf("stdout line %d: expected end of output, got %s", n, quoteNear(g, 0))
		case gotEnd:
			return fmt.Sprintf("stdout line %d: expected %s, got end of output", n, quoteNear(w, 0))
		case !bytes.Equal(w, g) || wantNL != gotNL:
			if bytes.Equal(w, g) { // show the newline that differs
				if wantNL {
					w = append(bytes.Clone(w), '\n')
				} else {
					g = append(bytes.Clone(g), '\n')
				}
			}
			at := 0
			for at < min(len(w), len(g)) && w[at] == g[at] {
				at++
			}
			return fmt.Sprintf("stdout line %d: expected %s, got %s", n, quoteNear(w, at), quoteNear(g, at))
		}
		want, got = wantRest, gotRest
	}
}
