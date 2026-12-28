package debug

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Help and "show user" text as GDB 12.1 and 18.1 print it.
var fakeHelp = map[string]string{
	"RC.2":    "reverse-continue, RC.2, rc\nContinue backward.\n",
	"xx":      "continue, xx, fg, c\nContinue program being debugged, after signal or breakpoint.\n",
	"rr1":     "reverse-continue, rr1, rc\nContinue program being debugged but run it in reverse.\n",
	"sv":      "set variable, sv, set var\nEvaluate expression EXP and assign result to variable VAR.\n",
	"set zz":  "set variable, set zz, set var\nEvaluate expression EXP and assign result to variable VAR.\n",
	"spe":     "set print elements, spe\nSet limit on array elements to print.\n",
	"ta":      "thread apply all, ta\nApply a command to all threads.\n",
	"qq":      "with, qq, w\n  alias qq = with print pretty on --\nTemporarily set SETTING to VALUE.\n",
	"pp":      "print, pp, yy, inspect, p\n  alias pp = print -pretty --\nPrint value of expression EXP.\n",
	"p":       "print, pp, yy, inspect, p\n  alias pp = print -pretty --\nPrint value of expression EXP.\n",
	"jj":      "jump, jj, j\nContinue program being debugged at specified line or address.\n",
	"back":    "back, then forth\nA documented user command.\n",
	"foo":     "User-defined.\n",
	"wr":      "User-defined.\n",
	"f2":      "wr, f2\nUser-defined.\n",
	"echo":    "Print a constant string.\n",
	"shell":   "shell, !\nExecute the rest of the line as a shell command.\n",
	"evl":     "User-defined.\n",
	"harm":    "User-defined.\n",
	"rec":     "User-defined.\n",
	"nest":    "User-defined.\n",
	"pre":     "User-defined.\n",
	"outer":   "User-defined.\n",
	"ha":      "User-defined.\n",
	"cond":    "User-defined.\n",
	"ev":      "eval, ev\nConstruct a GDB command and then evaluate it.\n",
	"printer": "User-defined.\n",
}

const fakeUsers = `User command "wr":
  set $arg0 = 1
User command "harm":
  echo hi\n
  python
x = 1
  end
  define later
    jump 1
  end
  commands 1
    if 1
      return
    end
  end
  document later
jump around
  end
  set $i = $argc
User command "back":
  reverse-continue
User command "rec":
  rec
User command "nest":
  wr $arg0
User command "outer":
  if 1
    xx
  end
User command "cond":
  if $rax = 1
  end
User command "printerr":
  return
User prefixcommand "pre":
User command "pre sub":
  jj 4
User command "evl":
  eval "%s 7", $arg0
User command "ha":
  sv $rsp = $arg0
User command "hook-shell":
  set var counter = 0

`

func fakeResolver(atEnd bool) *replayResolver {
	return &replayResolver{
		ask: func(cmds ...string) (string, error) {
			if format, ok := strings.CutPrefix(cmds[0], "printf "); ok {
				switch format {
				case `"%s 7", "jump"`:
					return "jump 7", nil
				case `"x/%dx $rsp", 4`:
					return "x/4x $rsp", nil
				case `"%s", "xx"`:
					return "xx", nil
				}
				return "", errors.New("printf")
			}
			help, ok := fakeHelp[strings.TrimPrefix(cmds[0], "help ")]
			if !ok {
				return "", errors.New("undefined command")
			}
			return help + fakeUsers, nil
		},
		atEnd:      atEnd,
		isRegister: func(name string) bool { return name == "rax" || name == "rsp" },
	}
}

func TestReplayResolve(t *testing.T) {
	for _, tc := range []struct {
		cmd, run string // run is what the engine routes; "" for cmd
		atEnd    bool
		err      error
	}{
		{cmd: "xx", run: "continue"},
		{cmd: "xx 3", run: "continue 3"},
		{cmd: "xx", atEnd: true, err: ErrReplayEnd},
		{cmd: "rr1", run: "reverse-continue"},
		{cmd: "RC.2", run: "reverse-continue"},
		{cmd: "qq xx", run: "with print pretty on -- continue"},
		{cmd: "ta xx", run: "thread apply all continue"},
		{cmd: "jj 7", err: ErrReplayReadOnly},
		{cmd: "sv $rax = 1", err: ErrReplayReadOnly},
		{cmd: "set zz counter=1", err: ErrReplayReadOnly},
		{cmd: "sv $mine = 1"},
		{cmd: "spe 20"},
		{cmd: "pp $rsp"},
		{cmd: "p/x $rax"},
		{cmd: "pp $rax++", err: ErrReplayReadOnly},
		{cmd: "back", err: errIndirectReverse},
		{cmd: "harm"},
		{cmd: "harm", atEnd: true},
		{cmd: "wr $mine"},
		{cmd: "wr $rax", err: ErrReplayReadOnly},
		{cmd: "f2 $rax", err: ErrReplayReadOnly},
		{cmd: "nest $rsp", err: ErrReplayReadOnly},
		{cmd: "nest $mine"},
		{cmd: "ha 4", err: ErrReplayReadOnly},
		{cmd: "outer"},
		{cmd: "outer", atEnd: true, err: ErrReplayEnd},
		{cmd: "cond", err: ErrReplayReadOnly},
		{cmd: "evl jump", err: errUnreadableEval},
		{cmd: "pre sub", err: ErrReplayReadOnly},
		{cmd: "rec"},                                // calls itself
		{cmd: "shell true", err: ErrReplayReadOnly}, // its hook writes
		{cmd: "pipe xx | cat", atEnd: true, err: ErrReplayEnd},
		{cmd: "| jj 3 | cat", err: ErrReplayReadOnly},
		{cmd: "pipe -d XX back XX cat", err: errIndirectReverse},
		{cmd: "pipe info registers | grep rax"},
		{cmd: `interpreter-exec console "jj 3"`, err: ErrReplayReadOnly},
		{cmd: `interpreter-exec console "info frame"`},
		{cmd: `eval "jump 7"`, err: ErrReplayReadOnly},
		{cmd: `eval "%s 7", "jump"`, err: ErrReplayReadOnly},
		{cmd: `ev "%s", "xx"`, run: "continue"},
		{cmd: `eval "x/%dx $rsp", 4`},
		{cmd: `eval "echo %d", $rax = 1`, err: ErrReplayReadOnly},
		{cmd: `eval "set $rax = %d", 1`, err: ErrReplayReadOnly},
		{cmd: "nosuch 1"}, // GDB refuses it
	} {
		run, err := fakeResolver(tc.atEnd).resolve(tc.cmd)
		if tc.err != nil {
			assert.ErrorIs(t, err, tc.err, "%q", tc.cmd)
			continue
		}
		want := tc.run
		if want == "" {
			want = tc.cmd
		}
		assert.NoError(t, err, "%q", tc.cmd)
		assert.Equal(t, want, run, "%q", tc.cmd)
	}
}

// Without an answer from GDB only the typed text is checked, as before.
func TestReplayResolveWithoutGDB(t *testing.T) {
	r := fakeResolver(false)
	r.ask = func(...string) (string, error) { return "", errors.New("timeout") }
	for _, cmd := range []string{"xx", "harm", `eval "%s", "xx"`} {
		run, err := r.resolve(cmd)
		assert.NoError(t, err, "%q", cmd)
		assert.Equal(t, cmd, run, "%q", cmd)
	}
	_, err := r.resolve("set $rax = 1")
	assert.ErrorIs(t, err, ErrReplayReadOnly)
}

// An abbreviation costs no more round trips than a full name.
func TestReplayResolveAsksOnce(t *testing.T) {
	for _, cmd := range []string{"p $rax", "xx", "jj 1", "foo"} {
		r, asked := fakeResolver(false), 0
		ask := r.ask
		r.ask = func(cmds ...string) (string, error) { asked++; return ask(cmds...) }
		_, _ = r.resolve(cmd)
		assert.Equal(t, 1, asked, "%q", cmd)
	}
}

// A script can call what it has only just defined.
func TestReplayResolveScriptDefinitions(t *testing.T) {
	for script, want := range map[string]error{
		"define mk\n set $arg0 = 1\nend\nmk $rax":             ErrReplayReadOnly,
		"define mk\n if 1\n  return\n end\nend\nmk":           ErrReplayReadOnly,
		"define mk\n jump 1\nend\necho unused":                nil,
		"define hook-shell\n return\nend\nshell true":         ErrReplayReadOnly,
		"define mk\n set $arg0 = 1\nend\nmk $mine":            nil,
		"define mk\n python\nx = 1\n end\n return\nend\n\nmk": ErrReplayReadOnly,
	} {
		r := fakeResolver(false)
		r.readScript = func(string) []string { return strings.Split(script, "\n") }
		_, err := r.resolve("source s.gdb")
		assert.ErrorIs(t, err, want, "%q", script)
	}
}

func TestScriptLines(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.gdb", "a.py"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("echo\njump 1\n"), 0o600))
	}
	for args, read := range map[string]bool{
		"a.gdb": true, "-v a.gdb": true, "-s -v " + filepath.Join(dir, "a.gdb"): true,
		"a.py": false, "missing.gdb": false, ".": false, "/dev/zero": false,
	} {
		assert.Equal(t, read, scriptLines(args, dir) != nil, "%q", args)
	}
	r := fakeResolver(false)
	r.readScript = func(args string) []string { return scriptLines(args, dir) }
	_, err := r.resolve("source a.gdb")
	assert.ErrorIs(t, err, ErrReplayReadOnly)
	_, err = r.resolve("source a.py")
	assert.NoError(t, err)
}
