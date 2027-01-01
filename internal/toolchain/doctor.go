package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// doctorTimeout bounds each version probe so a hung binary cannot stall
// --doctor. The first start of clang after a boot can take over five seconds.
const doctorTimeout = 30 * time.Second

// minGDBMajor is the oldest GDB whose MI3 output the debug engine is tested against.
const minGDBMajor = 12

var versionRe = regexp.MustCompile(`(\d+)\.\d+`)

// ToolStatus reports one external binary the IDE shells out to.
type ToolStatus struct {
	Name    string
	Path    string // "" when not on PATH
	Version string // first non-empty line of the version output
	Err     error  // not found, or the version command failed
	// OptionalFor names the one feature that needs this tool, whose absence is
	// then reported but is not a failure. It is "" for a required tool.
	OptionalFor string
}

// Doctor probes every binary the IDE depends on, in a stable order, so
// `ayra-ide --doctor` can show a missing toolchain without opening a window.
// NASM is the only tool that takes -v instead of --version.
func Doctor(ctx context.Context) []ToolStatus {
	clang := checkTool(ctx, "clang", "--version")
	clang.OptionalFor = "the Clang assembler"
	rr := checkTool(ctx, "rr", "--version")
	rr.OptionalFor = "Record and Replay"
	qemu := checkTool(ctx, "qemu-system-x86_64", "--version")
	qemu.OptionalFor = "boot sectors and kernels"
	claude := checkTool(ctx, "claude", "--version")
	claude.OptionalFor = "AI Explain through Claude Code"
	codex := checkTool(ctx, "codex", "--version")
	codex.OptionalFor = "AI Explain through Codex"
	return []ToolStatus{
		checkTool(ctx, "as", "--version"),
		checkTool(ctx, "ld", "--version"),
		checkTool(ctx, "objdump", "--version"),
		checkTool(ctx, "gcc", "--version"),
		checkTool(ctx, "gdb", "--version"),
		checkTool(ctx, "nasm", "-v"),
		clang,
		rr,
		qemu,
		claude,
		codex,
	}
}

// StatusWord returns "warn" for a GDB older than minGDBMajor and "ok" otherwise.
// It is advisory only: an unparsable version or a non-GDB tool is "ok" because
// the probe already proved the binary runs.
func StatusWord(st ToolStatus) string {
	if st.Name != "gdb" {
		return "ok"
	}
	m := versionRe.FindStringSubmatch(st.Version)
	if m == nil {
		return "ok"
	}
	if major, err := strconv.Atoi(m[1]); err == nil && major < minGDBMajor {
		return "warn"
	}
	return "ok"
}

func checkTool(ctx context.Context, name string, args ...string) ToolStatus {
	st := ToolStatus{Name: name}
	path, err := exec.LookPath(name)
	if err == nil {
		path, err = filepath.Abs(path) // the probe runs in another directory
	}
	if err != nil {
		if errors.Is(err, exec.ErrDot) {
			st.Path = path // found through a relative PATH entry, so not "missing"
		}
		st.Err = err
		return st
	}
	st.Path = path

	ctx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	// Not the user's project or environment: a version probe needs neither, and
	// an AI CLI must not get the API key.
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = os.TempDir()
	cmd.Env = ToolEnv(cmd.Dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		st.Err = fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		return st
	}
	for line := range strings.Lines(string(out)) {
		if line = strings.TrimSpace(line); line != "" {
			st.Version = line
			return st
		}
	}
	st.Err = errors.New("version command printed nothing")
	return st
}
