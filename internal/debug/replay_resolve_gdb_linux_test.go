package debug

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The answers the resolver reads differ between GDB versions, so it is checked
// against the installed one. It needs no program.
func TestGDBResolvesIndirectCommands(t *testing.T) {
	if _, err := exec.LookPath("gdb"); err != nil {
		t.Skip("gdb not found")
	}
	cmd := exec.Command("gdb", "--interpreter=mi3", "--quiet", "--nx")
	stdin, err := cmd.StdinPipe()
	require.NoError(t, err)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	s := &gdbSession{conn: newMIConn(stdout, stdin)}
	s.conn.setOnRecord(s.handleRecord)
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()

	script := filepath.Join(t.TempDir(), "defs.gdb")
	require.NoError(t, os.WriteFile(script, []byte(`define wr
  set $arg0 = 1
end
define harm
  python
if 1:
    x = 1
  end
  echo hi\n
end
document harm
writes, nothing
end
define back
  reverse-continue
end
define-prefix pre
define pre sub
  jump 1
end
alias xx = continue
alias rr1 = reverse-continue
alias RC.2 = reverse-continue
alias sv = set var
alias spe = set print elements
alias pp = print -pretty --
alias -- qq = with print pretty on --
alias w2 = wr
`), 0o600))
	_, err = s.conn.command(ctx, "-interpreter-exec console "+miQuote("source "+script))
	require.NoError(t, err)

	isRegister := func(name string) bool { return name == "rax" }
	for cmd, want := range map[string]string{
		"xx": "continue", "rr1": "reverse-continue", "RC.2": "reverse-continue", "qq xx": "with print pretty on -- continue",
		"sto": "sto",
		// GDB 12 puts a string argument of eval into a program, so none here.
		`eval "%c%c", 120, 120`: "continue",
		"spe 20":                "spe 20", "pp $pc": "pp $pc", "harm": "harm", "har": "har", "wr $mine": "wr $mine",
		"set listsize 20": "set listsize 20", "nosuchcommand": "nosuchcommand", "info registers": "info registers",
	} {
		run, err := s.resolveReplayCommand(cmd, false, isRegister)
		assert.NoError(t, err, "%q", cmd)
		assert.Equal(t, want, run, "%q", cmd)
	}
	for cmd, want := range map[string]error{
		"sv $rax = 1": ErrReplayReadOnly, "wr $rax": ErrReplayReadOnly, "w2 $rax": ErrReplayReadOnly,
		"pre sub": ErrReplayReadOnly, "back": errIndirectReverse, "source " + script: nil,
	} {
		_, err := s.resolveReplayCommand(cmd, false, isRegister)
		assert.ErrorIs(t, err, want, "%q", cmd)
	}
	// A relative script is read from GDB's working directory.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.gdb"), []byte("jump 1\n"), 0o600))
	_, err = s.conn.command(ctx, "-environment-cd "+miQuote(dir))
	require.NoError(t, err)
	_, err = s.resolveReplayCommand("source bad.gdb", false, isRegister)
	assert.ErrorIs(t, err, ErrReplayReadOnly)
	assert.False(t, s.capturing)
}
