package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

const (
	// maxExpandedBytes bounds the text that includes add to a source, so
	// includes that multiply cannot fill memory.
	maxExpandedBytes = 16 << 20
	// expandedSourceName is the file in the build directory that holds the
	// expanded source.
	expandedSourceName = "ayra-ide-expanded.s"
)

var (
	errExpandedTooLarge = errors.New("included files expand to more than 16 MiB")

	// clangIncludeRe captures the labels and the file of a statement that
	// includes one whose name needs no escapes.
	clangIncludeRe = regexp.MustCompile(`^((?:[\w.$@]+:\s*)*)(?i:\.include)\s*"([^"\\]+)"$`)
	// clangEndRe finds .end, after which Clang reads nothing.
	clangEndRe = regexp.MustCompile(`(?i)(?:^|[\s:])\.end(?:[^\w.$@:]|$)`)
	// clangBlockRe captures the directive that opens or closes a macro or
	// repeat block, after any labels.
	clangBlockRe = regexp.MustCompile(`^(?:[\w.$@]+:\s*)*(?i:\.(?:(macro|rept|rep|irpc?)|endm|endmacro|endr))(?:[^\w.$@:]|$)`)
	// clangCondRe does the same for a conditional block.
	clangCondRe = regexp.MustCompile(`^(?:[\w.$@]+:\s*)*(?i:\.(?:(if\w*)|endif))(?:[^\w.$@:]|$)`)
)

// expandIncludes replaces the .include directives of src, the text of srcPath,
// with the files they name, looked up in dirs in order. Clang credits included
// code to the including file, so each piece is preceded by a `# line "file"`
// marker that names where it really comes from. changed is false when src has
// no include to mark.
//
// A directive stays as written when it is inside a macro or repeat block, shares its line with another statement, names a file that is missing
// or already being expanded, or when a marker or the surrounding text could
// not survive the expansion. Clang then handles it, or reports it at the
// marked line. The errors are more than 16 MiB of included text, and a file
// that includes itself with nothing to stop it, which Clang would read forever.
func expandIncludes(srcPath, src string, dirs []string) (out string, changed bool, err error) {
	if !markable(srcPath) {
		return src, false, nil
	}
	e := includeExpander{dirs: dirs, written: -len(src)}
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
	written int // bytes ever added to out beyond the source's own, so discarded work counts too
	changed bool
	guarded bool // the include being expanded is in a conditional block of any open file
	ended   bool // there was an .end, after which Clang reads nothing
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
// when the text ends inside a block comment, string, macro or repeat block, which
// would swallow whatever is written after it, or when its conditional blocks
// do not pair up: Clang does not read a file that is included where it skips.
func (e *includeExpander) file(path, text string) (balanced bool, err error) {
	if err := e.mark(1, path); err != nil {
		return false, err
	}
	var (
		open       lang.ClangOpen // the comment or string that the lines read end inside
		depth      int            // open macro and repeat blocks
		conds, low int            // open conditional blocks, and the fewest there were
		line       int
		start, end int // the lines text[start:end] are read, not yet written
	)
	for raw := range strings.Lines(text) {
		line++
		end += len(raw)
		var stmts []string
		spans := open != lang.ClangNothing
		stmts, open = lang.SplitClangStatements(raw, open)
		if open != lang.ClangNothing {
			continue
		}
		// A comment or string does not end a statement, so lines it spans are
		// read as one.
		chunk := text[start:end]
		start = end
		if spans {
			stmts, _ = lang.SplitClangStatements(chunk, lang.ClangNothing)
		}

		if depth == 0 && len(stmts) == 1 {
			if m := clangIncludeRe.FindStringSubmatch(stmts[0]); m != nil {
				e.changed = true
				start := len(e.out)
				if m[1] != "" {
					if err := e.write(m[1] + "\n"); err != nil {
						return false, err
					}
				}
				guarded := e.guarded
				e.guarded = guarded || conds != 0 || low != 0
				expanded, err := e.include(m[2], path, line)
				if err != nil {
					return false, err
				}
				e.guarded = guarded
				if !expanded {
					e.out = e.out[:start]
					if err := e.write(strings.TrimRight(chunk, "\r\n") + "\n"); err != nil {
						return false, err
					}
				}
				if err := e.mark(line+1, path); err != nil {
					return false, err
				}
				continue
			}
		}

		if err := e.write(chunk); err != nil {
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
			if m := clangCondRe.FindStringSubmatch(stmt); m != nil {
				if m[1] != "" {
					conds++
				} else {
					conds--
					low = min(low, conds)
				}
			}
			e.ended = e.ended || clangEndRe.MatchString(stmt)
			hasInclude = hasInclude || clangIncludeRe.MatchString(stmt)
		}
		// Clang loses count after any include it reads itself. A marker inside a
		// block would become part of its body.
		if hasInclude && depth == 0 && strings.HasSuffix(chunk, "\n") {
			e.changed = true
			if err := e.mark(line+1, path); err != nil {
				return false, err
			}
		}
	}
	if err := e.write(text[start:]); err != nil {
		return false, err
	}
	return depth == 0 && open == lang.ClangNothing && conds == 0 && low == 0, nil
}

// include writes the expansion of the file that target names on a line of the
// file from, and reports whether it could. When it reports false, nothing was
// added to the output.
func (e *includeExpander) include(target, from string, line int) (bool, error) {
	path, st := e.find(target)
	if st == nil || !markable(path) {
		return false, nil
	}
	for _, f := range e.open {
		if os.SameFile(f, st) {
			if !e.guarded && !e.ended {
				return false, fmt.Errorf("%s:%d: error: endless include: %q is still being read here, and no .if stops it", from, line, target)
			}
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

// find returns the absolute path of the first regular file target names, or a
// nil FileInfo.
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
			if abs, err := filepath.Abs(path); err == nil {
				path = abs
			}
			return path, st
		}
	}
	return "", nil
}

// markable reports whether path can be written in a line marker, which has no
// escapes that both Clang and the debugger read back.
func markable(path string) bool { return !strings.ContainsAny(path, "\"\\\r\n") }

// ExtraIncludeDirs returns the include directories that flags, extra arguments
// for the assembler kind, name, as absolute paths in the order it searches
// them. A build searches them after BuildRequest.IncludePaths. Clang takes its
// own options first, then those passed on with -Wa or -Xassembler. Relative
// ones are taken from base, or from the current directory when that is "".
func ExtraIncludeDirs(kind Kind, flags []string, base string) []string {
	var driver, assembler []string
	for i := 0; i < len(flags); i++ {
		switch flag := flags[i]; {
		case strings.HasPrefix(flag, "-Wa,"):
			assembler = append(assembler, strings.Split(flag, ",")[1:]...)
		case flag == "-Xassembler" && i+1 < len(flags):
			i++
			assembler = append(assembler, flags[i])
		case flag == "-Xclang":
			i++ // its value is not an option of the driver
		default:
			driver = append(driver, flag)
		}
	}
	var dirs []string
	for _, group := range [][]string{driver, assembler} {
		for i := 0; i < len(group); i++ {
			flag := group[i]
			if rest, ok := strings.CutPrefix(flag, "-i"); ok && kind == KindNASM {
				flag = "-I" + rest // its other spelling
			}
			dir, found := strings.CutPrefix(flag, "--include-directory=")
			if !found {
				dir, found = strings.CutPrefix(flag, "-I")
			}
			if flag == "-I" || flag == "--include-directory" {
				i++
				if i == len(group) {
					break
				}
				dir, found = group[i], true
			}
			if !found || dir == "" {
				continue
			}
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(base, dir)
			}
			if abs, err := filepath.Abs(dir); err == nil {
				dirs = append(dirs, abs)
			}
		}
	}
	return dirs
}
