package ai

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const (
	cliStdoutLimit  = 1 << 20
	cliStderrLimit  = 4 << 10
	cliMessageLimit = 400
)

// CLI is an AI command-line agent used as an Explain provider. Only the values
// [LookupCLI] returns can be run: the arguments that restrict each agent are
// specific to it.
type CLI struct {
	Name    string // "Claude Code", shown in the preview
	Command string // "claude", looked up on PATH
	Note    string // what the CLI may do beyond sending the preview
}

// LookupCLI returns the CLI for a config provider; false for "http" and unknown
// values, so that a config can never name a program of its own.
func LookupCLI(provider string) (CLI, bool) {
	switch provider {
	case "claude":
		return CLI{
			Name:    "Claude Code",
			Command: "claude",
			Note:    "Claude Code runs with its tools turned off and may add its own instructions.",
		}, true
	case "codex":
		return CLI{
			Name:    "Codex",
			Command: "codex",
			Note:    "Codex adds its own instructions and may read other files on this machine.",
		}, true
	}
	return CLI{}, false
}

// invocation returns the argument list and stdin of one run. The user text goes
// only to stdin, because other users of the machine can read arguments.
func (c CLI) invocation(system, user string) (args []string, stdin string, err error) {
	switch c.Command {
	case "claude":
		return []string{
			"-p", "--tools", "", "--safe-mode", "--strict-mcp-config",
			"--no-session-persistence", "--system-prompt", system,
		}, user, nil
	case "codex":
		return []string{
			"exec", "--sandbox", "read-only", "--ephemeral", "--ignore-user-config",
			"--ignore-rules", "--skip-git-repo-check", "--color", "never", "-",
		}, system + "\n\n" + user, nil
	}
	return nil, "", fmt.Errorf("unknown AI CLI %q", c.Command)
}

// Complete runs the CLI once in an empty temporary directory and returns its
// answer. Cancelling ctx kills the CLI and every process it started, and the
// error then wraps ctx.Err(). It also fails when the CLI is not on PATH or
// only through a relative entry, exits with an error, prints nothing or prints
// more than 1 MiB.
func (c CLI) Complete(ctx context.Context, system, user string) (string, error) {
	args, stdin, err := c.invocation(system, user)
	if err != nil {
		return "", err
	}
	path, err := exec.LookPath(c.Command)
	if err != nil {
		if errors.Is(err, exec.ErrDot) {
			return "", fmt.Errorf("%s was found only through a relative PATH entry: %w", c.Name, err)
		}
		return "", fmt.Errorf("%s is not installed: %w", c.Name, err)
	}
	dir, err := os.MkdirTemp("", "ayra-ai-*")
	if err != nil {
		return "", fmt.Errorf("%s: %w", c.Name, err)
	}
	defer func() { _ = os.RemoveAll(dir) }()

	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	over := false
	stdout := &cliOutput{limit: cliStdoutLimit, full: func() { over = true; stop() }}
	stderr := &cliTail{}

	cmd := exec.CommandContext(runCtx, path, args...)
	cmd.Dir = dir
	cmd.Env = toolchain.ToolEnv(dir)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	kill := toolchain.KillGroupOnCancel(cmd)
	err = cmd.Run()
	kill()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the CLI exited 0; only a child still held its output open
	}

	answer := strings.TrimSpace(stdout.buf.String())
	switch {
	case ctx.Err() != nil:
		return "", fmt.Errorf("%s: %w", c.Name, ctx.Err())
	case over:
		return "", fmt.Errorf("%s: the answer is over 1 MiB", c.Name)
	case err != nil:
		msg := cmp.Or(cliMessage(string(stderr.buf)), cliMessage(answer))
		if msg == "" {
			return "", fmt.Errorf("%s: %w", c.Name, err)
		}
		return "", fmt.Errorf("%s: %s", c.Name, msg)
	case answer == "":
		return "", fmt.Errorf("%s returned no text", c.Name)
	}
	return answer, nil
}

// cliOutput keeps the first limit bytes a CLI writes and drops the rest,
// calling full when there is more. The buffer is a named field so that its
// ReadFrom cannot bypass Write.
type cliOutput struct {
	buf   bytes.Buffer
	limit int
	full  func()
}

func (w *cliOutput) Write(p []byte) (int, error) {
	keep := min(len(p), w.limit-w.buf.Len())
	w.buf.Write(p[:keep])
	if keep < len(p) {
		w.full()
	}
	return len(p), nil
}

// cliTail keeps the last cliStderrLimit bytes a CLI writes: a CLI prints its
// warnings first and the reason it failed last.
type cliTail struct{ buf []byte }

func (w *cliTail) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if drop := len(w.buf) - cliStderrLimit; drop > 0 {
		w.buf = w.buf[:copy(w.buf, w.buf[drop:])]
	}
	return len(p), nil
}

// cliMessage cuts what a failed CLI printed to its end, at most cliMessageLimit
// bytes, starting at a whole line when one begins there.
func cliMessage(s string) string {
	s = strings.TrimSpace(s)
	if cut := len(s) - cliMessageLimit; cut > 0 {
		tail := s[cut:]
		if s[cut-1] != '\n' {
			if _, rest, found := strings.Cut(tail, "\n"); found {
				tail = rest
			}
		}
		s = tail
	}
	return strings.TrimSpace(strings.ToValidUTF8(s, "")) // the cut can split a rune
}
