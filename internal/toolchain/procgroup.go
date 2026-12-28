package toolchain

import (
	"os"
	"os/exec"
	"slices"
	"strings"
)

// ToolEnv is the environment of a child that runs in dir rather than in the
// user's directory: without the AI API key, and with no PWD or OLDPWD naming
// the project. AI CLIs and version probes use it; build tools, the debugger and
// the user's programs inherit the IDE's own environment.
func ToolEnv(dir string) []string {
	// Go adds PWD itself only when Env is nil.
	return append(slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "AYRA_AI_API_KEY" || name == "OLDPWD"
	}), "PWD="+dir)
}

// KillGroupOnCancel puts cmd in its own process group, makes cancellation kill
// the group, and returns a function that kills what is left of it after Wait.
// cmd must come from exec.CommandContext and not be started yet. Wait is also
// bounded, so it can return exec.ErrWaitDelay when a process that exited 0 left
// a child holding its output open. Outside Linux only the started process is
// killed.
func KillGroupOnCancel(cmd *exec.Cmd) (kill func()) {
	ownProcessGroup(cmd)
	cmd.Cancel = func() error { return killProcessGroup(cmd) }
	cmd.WaitDelay = runWaitDelay
	return func() {
		if cmd.Process != nil {
			_ = killProcessGroup(cmd)
		}
	}
}
