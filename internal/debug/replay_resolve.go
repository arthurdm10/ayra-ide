package debug

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The console of an rr replay checks what a command runs, not only what was
// typed: GDB is asked what an alias stands for and what a user-defined command
// holds. --nx keeps .gdbinit out, so those come from the console, a sourced
// script or Python. What Python runs is not seen.

var (
	errIndirectReverse = errors.New("a user-defined command, script or pipe cannot run an rr replay backward: type the reverse command itself")
	errUnreadableEval  = errors.New("cannot tell which command this eval runs in an rr replay: type the command itself")

	reHelpName  = regexp.MustCompile(`^[A-Za-z0-9_.!|-]+( [A-Za-z0-9_.-]+)*$`)
	reUserName  = regexp.MustCompile(`^User (?:prefix)?command "(.+)":$`)
	reUserStart = regexp.MustCompile(`(?m)^User (?:prefix)?command "`)
	reArg       = regexp.MustCompile(`\$arg(c|\d+)`)
)

// maxResolveDepth bounds aliases of aliases and commands that call commands.
// What lies deeper is not checked.
const maxResolveDepth = 8

// replayResolver checks one console command of an rr replay.
type replayResolver struct {
	// ask runs GDB console commands that change nothing and returns their output.
	ask        func(cmds ...string) (string, error)
	readScript func(args string) []string // nil when the file is not checked
	atEnd      bool
	isRegister func(string) bool

	users   map[string][]string // user-defined commands and their bodies
	defined map[string][]string // those a sourced script is about to define
	help    map[string]string
}

// resolve returns why cmd must not run, and the command the engine is to treat
// it as: what cmd stands for when that runs the program, so that it is routed
// like the command itself, and cmd otherwise. When GDB does not answer, the
// check of the typed text stands.
func (r *replayResolver) resolve(cmd string) (string, error) {
	run, _ := r.expand(cmd)
	inner, _ := innerCommand(run)
	// printf shows what eval would run, unless evaluating its values twice
	// would change something.
	if word, rest := commandWord(inner); namesCommand(word, [2]string{"eval", "ev"}) {
		_, values, ok := splitFormat(rest)
		if op, _ := findAssignment(values); ok && op == "" {
			text, err := r.ask("printf " + strings.TrimSpace(rest))
			if err == nil && !strings.ContainsAny(strings.TrimSpace(text), "\r\n\x00") {
				run, _ = r.expand(strings.TrimSuffix(run, inner) + strings.TrimSpace(text))
			}
		}
	}
	if err := r.check(run, 0); err != nil {
		return cmd, err
	}
	inner, _ = innerCommand(run)
	if word, _ := commandWord(inner); namesCommand(word, forwardCommands...) || isReverseExec(run) {
		return run, nil
	}
	return cmd, nil
}

// query returns the help text of name, and reads the user-defined commands
// along with it. help fails for a name GDB does not know.
func (r *replayResolver) query(name string) string {
	if text, ok := r.help[name]; ok {
		return text
	}
	out, err := r.ask("help "+name, "show user")
	if err != nil {
		out = ""
	}
	text := out
	if loc := reUserStart.FindStringIndex(out); loc != nil {
		text = out[:loc[0]]
		r.users = parseShowUser(out[loc[0]:])
	}
	if r.help == nil {
		r.help = map[string]string{}
	}
	r.help[name] = text
	return text
}

// expand replaces the aliases at the head of cmd, also behind "with" and
// "apply" prefixes. aliased reports that GDB knows the head as a command that
// has aliases, so it is not an abbreviated user command.
func (r *replayResolver) expand(cmd string) (expanded string, aliased bool) {
	for range maxResolveDepth {
		inner, _ := innerCommand(cmd)
		word, rest := commandWord(inner)
		if word == "set" {
			sub, after := commandWord(strings.TrimSpace(rest))
			if first, _ := utf8.DecodeRuneInString(sub); !unicode.IsLetter(first) {
				break
			}
			word, rest = "set "+sub, after
		}
		if word == "" {
			break
		}
		help := r.query(word)
		name, ok := aliasedCommand(help, word)
		if !ok {
			break
		}
		aliased = true
		// The same text answers for the command's own name: no second query.
		first, _, _ := strings.Cut(help, ",")
		if _, cached := r.help[first]; !cached {
			r.help[first] = help
		}
		next := strings.TrimSuffix(cmd, inner) + name + rest
		if next == cmd {
			break
		}
		cmd = next
	}
	return cmd, aliased
}

// aliasedCommand reads what word stands for from `help word`, which starts
// with the command's name and its aliases when it has any:
//
//	print, pp, inspect, p
//	  alias pp = print -pretty --
func aliasedCommand(help, word string) (string, bool) {
	lines := strings.Split(help, "\n")
	names := strings.Split(strings.TrimSpace(lines[0]), ", ")
	// The first line of a command without aliases is its documentation.
	if len(names) < 2 || slices.ContainsFunc(names, func(n string) bool { return !reHelpName.MatchString(n) }) ||
		!slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, word) }) {
		return "", false
	}
	exact := slices.Contains(names, word)
	var defs []string
	for _, line := range lines[1:] {
		def, ok := strings.CutPrefix(line, "  alias ")
		if !ok {
			break
		}
		if name, body, ok := strings.Cut(def, " = "); ok && (name == word || !exact && strings.HasPrefix(name, word)) {
			defs = append(defs, body)
		}
	}
	if len(defs) == 1 {
		return defs[0], true
	}
	return names[0], true
}

// check returns why cmd, or anything it is seen to run, must not run.
func (r *replayResolver) check(cmd string, depth int) error {
	if depth > maxResolveDepth {
		return nil
	}
	cmd, aliased := r.expand(cmd)
	if err := replayRefusal(cmd, r.atEnd, r.isRegister); err != nil {
		return err
	}
	if depth > 0 && isReverseExec(cmd) {
		return errIndirectReverse
	}
	inner, _ := innerCommand(cmd)
	word, rest := commandWord(inner)
	if after, ok := strings.CutPrefix(inner, "|"); ok {
		word, rest = "pipe", after
	}
	rest = strings.TrimSpace(rest)
	switch {
	case namesCommand(word, [2]string{"pipe", "pip"}):
		if err := r.check(pipedCommand(rest), depth+1); err != nil {
			return err
		}
	case namesCommand(word, [2]string{"eval", "ev"}):
		format, values, ok := splitFormat(rest)
		if !ok {
			break
		}
		if writesProgram(strings.TrimLeft(values, ", "), r.isRegister) {
			return ErrReplayReadOnly
		}
		// A typed eval gets here only when GDB could not say what it runs.
		if strings.HasPrefix(format, "%") && depth > 0 {
			return errUnreadableEval
		}
		if err := r.check(format, depth+1); err != nil {
			return err
		}
	case namesCommand(word, [2]string{"interpreter-exec", "inte"}):
		for _, sub := range consoleArguments(rest) {
			if err := r.check(sub, depth+1); err != nil {
				return err
			}
		}
	case namesCommand(word, [2]string{"source", "so"}):
		if r.readScript != nil {
			if err := r.checkLines("source", r.readScript(rest), nil, depth); err != nil {
				return err
			}
		}
	}
	return r.checkUser(cmd, word, rest, aliased, depth)
}

// checkUser checks the bodies of the user-defined command and hooks that cmd,
// whose head is word, runs.
func (r *replayResolver) checkUser(cmd, word, rest string, aliased bool, depth int) error {
	if word == "" {
		return nil
	}
	users := map[string][]string{}
	maps.Copy(users, r.users)
	maps.Copy(users, r.defined)
	names := slices.Sorted(maps.Keys(users))
	sub, after := commandWord(rest)
	name, args := word, rest
	switch {
	case users[word+" "+sub] != nil:
		name, args = word+" "+sub, after
	case users[word] == nil && !aliased && !namesCommand(word, forwardCommands...) && !namesCommand(word, expressionCommands...):
		matches := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !strings.HasPrefix(n, word) })
		if len(matches) == 1 {
			name = matches[0]
		}
	}
	if err := r.checkLines(name, users[name], strings.Fields(args), depth); err != nil {
		return err
	}
	runs := namesCommand(word, forwardCommands...) || isReverseExec(cmd)
	for _, hook := range names {
		hooked, ok := strings.CutPrefix(hook, "hook-")
		if !ok {
			hooked, ok = strings.CutPrefix(hook, "hookpost-")
		}
		if ok && (hooked == word || !aliased && strings.HasPrefix(hooked, word) || hooked == "stop" && runs) {
			if err := r.checkLines(hook, users[hook], nil, depth); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkLines checks the lines of a user-defined command or a script as they
// run with args.
func (r *replayResolver) checkLines(from string, lines, args []string, depth int) error {
	verbatim := false // Python, Guile or documentation up to "end"
	skip := 0         // blocks deep inside a definition, which runs nothing yet
	defining := ""    // the command whose body is being skipped
	for _, line := range lines {
		if defining != "" {
			r.defined[defining] = append(r.defined[defining], line)
		}
		line = strings.TrimSpace(line)
		if args != nil {
			line = reArg.ReplaceAllStringFunc(line, func(m string) string {
				if m == "$argc" {
					return strconv.Itoa(len(args))
				}
				if i, err := strconv.Atoi(m[len("$arg"):]); err == nil && i < len(args) {
					return args[i]
				}
				return m
			})
		}
		word, rest := commandWord(line)
		rest = strings.TrimSpace(rest)
		switch {
		case verbatim:
			verbatim = line != "end"
		case line == "" || strings.HasPrefix(line, "#"):
		case word == "document" || rest == "" && slices.Contains([]string{"python", "py", "python-interactive", "pi", "guile", "gu", "compile"}, word):
			verbatim = true
		case word == "define" || word == "commands":
			if skip == 0 && word == "define" {
				if r.defined == nil {
					r.defined = map[string][]string{}
				}
				defining, r.defined[rest] = rest, []string{}
			}
			skip++
		case skip > 0:
			switch word {
			case "if", "while":
				skip++
			case "end":
				if skip--; skip == 0 {
					defining = ""
				}
			}
		case word == "if" || word == "while":
			if reSiginfo.MatchString(rest) {
				return fmt.Errorf("%s runs %q: %w", from, line, errReplaySiginfo)
			}
			if writesProgram(rest, r.isRegister) {
				return fmt.Errorf("%s runs %q: %w", from, line, ErrReplayReadOnly)
			}
		case slices.Contains([]string{"end", "else", "loop_break", "loop_continue", "silent"}, word):
		default:
			if err := r.check(line, depth+1); err != nil {
				return fmt.Errorf("%s runs %q: %w", from, line, err)
			}
		}
	}
	return nil
}

// parseShowUser returns the body of each command `show user` lists.
func parseShowUser(text string) map[string][]string {
	users := map[string][]string{}
	name := ""
	for line := range strings.SplitSeq(text, "\n") {
		if m := reUserName.FindStringSubmatch(line); m != nil {
			name = m[1]
			users[name] = []string{}
		} else if name != "" {
			users[name] = append(users[name], line)
		}
	}
	return users
}

// pipedCommand returns the GDB command of "pipe [-d DELIM] COMMAND | SHELL".
func pipedCommand(args string) string {
	delim := "|"
	if after, ok := strings.CutPrefix(args, "-d "); ok {
		delim, args, _ = strings.Cut(strings.TrimSpace(after), " ")
	}
	cmd, _, _ := strings.Cut(args, delim)
	return strings.TrimSpace(cmd)
}

// splitFormat splits the arguments of eval into the format string, without its
// quotes and escapes, and the values that follow.
func splitFormat(args string) (format, values string, ok bool) {
	quoted, err := strconv.QuotedPrefix(strings.TrimSpace(args))
	if err != nil || quoted[0] != '"' {
		return "", "", false
	}
	format, err = strconv.Unquote(quoted)
	return strings.TrimSpace(format), strings.TrimSpace(args)[len(quoted):], err == nil
}

// consoleArguments returns the commands of "interpreter-exec console ...".
func consoleArguments(args string) []string {
	interp, rest, _ := strings.Cut(args, " ")
	if strings.Trim(interp, `"`) != "console" {
		return nil
	}
	var cmds []string
	for rest = strings.TrimSpace(rest); rest != ""; rest = strings.TrimSpace(rest) {
		if quoted, err := strconv.QuotedPrefix(rest); err == nil && quoted[0] == '"' {
			cmd, _ := strconv.Unquote(quoted)
			cmds, rest = append(cmds, cmd), rest[len(quoted):]
			continue
		}
		var word string
		word, rest, _ = strings.Cut(rest, " ")
		cmds = append(cmds, word)
	}
	return cmds
}

// maxScriptBytes is the most of a sourced script that is checked.
const maxScriptBytes = 1 << 20

// scriptLines returns the GDB script that `source args` reads, with cwd as
// GDB's working directory. It returns nil for Python and Guile scripts and for
// a file it cannot read, which includes one GDB finds on its search path.
func scriptLines(args, cwd string) []string {
	for _, flag := range []string{"-s ", "-v ", "-s ", "-v "} {
		args = strings.TrimSpace(strings.TrimPrefix(args, flag))
	}
	if ext := filepath.Ext(args); ext == ".py" || ext == ".scm" {
		return nil
	}
	if rest, ok := strings.CutPrefix(args, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			args = filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(args) {
		args = filepath.Join(cwd, args)
	}
	// Reading a FIFO or a device would not end.
	if info, err := os.Stat(args); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(args)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxScriptBytes))
	if err != nil {
		return nil
	}
	return strings.Split(string(data), "\n")
}

// resolveReplayCommand applies replayResolver to cmd through s's GDB.
func (s *gdbSession) resolveReplayCommand(cmd string, atEnd bool, isRegister func(string) bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	r := &replayResolver{
		ask: func(cmds ...string) (string, error) { return s.captureConsole(ctx, cmds...) },
		readScript: func(args string) []string {
			rec, err := s.conn.command(ctx, "-environment-pwd")
			if err != nil {
				return nil
			}
			return scriptLines(args, extractField(rec.Line, "cwd"))
		},
		atEnd:      atEnd,
		isRegister: isRegister,
	}
	return r.resolve(cmd)
}
