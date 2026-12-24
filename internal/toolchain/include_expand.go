package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"asm-ide/internal/lang"
)

// maxExpandedBytes bounds the expanded source, so includes that multiply
// cannot fill memory.
const maxExpandedBytes = 16 << 20

var (
	errExpandedTooLarge = errors.New("included files expand to more than 16 MiB")

	// clangIncludeRe matches a statement that only includes a file whose name
	// needs no escapes.
	clangIncludeRe = regexp.MustCompile(`^(?i:\.include)\s*"([^"\\]+)"$`)
	// clangBlockRe captures the directive that opens or closes a macro or
	// repeat block, after any labels.
	clangBlockRe = regexp.MustCompile(`^(?:[\w.$@]+:\s*)*(?i:\.(?:(macro|rept|rep|irpc?)|endm|endmacro|endr))(?:\s|$)`)
)

// expandIncludes replaces the .include directives of src, the text of srcPath,
// with the files they name, looked up in dirs in order. Clang credits included
// code to the including file, so each piece is preceded by a `# line "file"`
// marker that names where it really comes from. changed is false when src has
// no include to mark.
//
// A directive stays as written when it is inside a comment, macro or repeat
// block, shares its line with another statement, names a file that is missing
// or already being expanded, or when a marker or the surrounding text could
// not survive the expansion. Clang then handles it, or reports it at the
// marked line. The only error is output over 16 MiB.
func expandIncludes(srcPath, src string, dirs []string) (out string, changed bool, err error) {
	if !markable(srcPath) {
		return src, false, nil
	}
	e := includeExpander{dirs: dirs}
	if st, err := os.Stat(srcPath); err == nil {
		e.open = append(e.open, st)
	}
	if _, err := e.file(srcPath, src); err != nil {
		return "", false, err
	}
	if !e.changed {
		return src, false, nil
	}
	return string(e.out), true, nil
}

type includeExpander struct {
	dirs    []string
	open    []fs.FileInfo // files being expanded, outermost first
	out     []byte
	written int // bytes ever added to out, so discarded work counts too
	changed bool
}

func (e *includeExpander) write(s string) error {
	if e.written += len(s); e.written > maxExpandedBytes {
		return errExpandedTooLarge
	}
	e.out = append(e.out, s...)
	return nil
}

func (e *includeExpander) mark(line int, path string) error {
	return e.write(fmt.Sprintf("# %d \"%s\"\n", line, path))
}

// file writes the expansion of text, the contents of path. balanced is false
// when the text ends inside a block comment, macro or repeat block, which
// would swallow whatever is written after it.
func (e *includeExpander) file(path, text string) (balanced bool, err error) {
	if err := e.mark(1, path); err != nil {
		return false, err
	}
	var (
		inComment bool
		depth     int // open macro and repeat blocks
		line      int
	)
	for raw := range strings.Lines(text) {
		line++
		startsInComment := inComment
		var stmts []string
		stmts, inComment = lang.SplitClangStatements(raw, inComment)

		if depth == 0 && !startsInComment && !inComment && len(stmts) == 1 {
			if m := clangIncludeRe.FindStringSubmatch(stmts[0]); m != nil {
				e.changed = true
				expanded, err := e.include(m[1])
				if err != nil {
					return false, err
				}
				if !expanded {
					if err := e.write(strings.TrimRight(raw, "\r\n") + "\n"); err != nil {
						return false, err
					}
				}
				if err := e.mark(line+1, path); err != nil {
					return false, err
				}
				continue
			}
		}

		if err := e.write(raw); err != nil {
			return false, err
		}
		hasInclude := false
		for _, stmt := range stmts {
			if m := clangBlockRe.FindStringSubmatch(stmt); m != nil {
				if m[1] != "" {
					depth++
				} else {
					depth = max(depth-1, 0)
				}
			}
			hasInclude = hasInclude || clangIncludeRe.MatchString(stmt)
		}
		// Clang loses count after any include it reads itself. A marker inside a
		// block would become part of its body.
		if hasInclude && depth == 0 && !inComment && strings.HasSuffix(raw, "\n") {
			e.changed = true
			if err := e.mark(line+1, path); err != nil {
				return false, err
			}
		}
	}
	return depth == 0 && !inComment, nil
}

// include writes the expansion of the file target names and reports whether it
// could. When it reports false, nothing was added to the output.
func (e *includeExpander) include(target string) (bool, error) {
	path, st := e.find(target)
	if st == nil || !markable(path) {
		return false, nil
	}
	for _, f := range e.open {
		if os.SameFile(f, st) {
			return false, nil
		}
	}
	if st.Size() > maxExpandedBytes {
		return false, errExpandedTooLarge
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return false, nil //nolint:nilerr // Clang reports the unreadable file at the directive.
	}

	start := len(e.out)
	e.open = append(e.open, st)
	balanced, err := e.file(path, string(text))
	e.open = e.open[:len(e.open)-1]
	if err != nil {
		return false, err
	}
	if !balanced {
		e.out = e.out[:start]
		return false, nil
	}
	if e.out[len(e.out)-1] != '\n' {
		if err := e.write("\n"); err != nil {
			return false, err
		}
	}
	return true, nil
}

// find returns the first regular file target names, or a nil FileInfo.
func (e *includeExpander) find(target string) (string, fs.FileInfo) {
	candidates := []string{target}
	if !filepath.IsAbs(target) {
		candidates = candidates[:0]
		for _, dir := range e.dirs {
			candidates = append(candidates, filepath.Join(dir, target))
		}
	}
	for _, path := range candidates {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path, st
		}
	}
	return "", nil
}

// markable reports whether path can be written in a line marker, which has no
// escapes that both Clang and the debugger read back.
func markable(path string) bool { return !strings.ContainsAny(path, "\"\\\r\n") }
