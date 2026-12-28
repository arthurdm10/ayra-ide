package lang

import (
	"cmp"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SkippedInclude is a directive that a move broke and that has to be changed by
// hand.
type SkippedInclude struct {
	Source string // workspace path after the move
	Line   int    // 1-based
	Target string // as written
	Reason string
}

// RelocateIncludes returns the include and incbin directives that no longer name
// the same file once every workspace path p has become moved(p). The first
// result maps the new path of a source to its changes, from the target as
// written to the target to write. The second lists, by source and line, the
// directives for which there is no such target: the new path cannot be written
// between quotes, or main sources that share the line need different ones.
//
// files holds the sources by workspace path and includeDirs the include_paths of
// the project, both as they were before the move. flagDirs are the folders that
// extra_asm_flags add; a move does not change those. before and after report whether
// a path was a file then and is one now; they are asked about paths outside the
// workspace too, which start with "..". Targets are looked up the way a build
// does it: in the folder of the main source, whichever file holds the
// directive, then in the root, in includeDirs and in flagDirs. All assemblers look for incbin files the same way. Those are never
// read as sources.
func RelocateIncludes(files map[string]string, includeDirs, flagDirs []string, assembler string, before, after func(string) bool, moved func(string) string) (map[string]map[string]string, []SkippedInclude) {
	r := relocation{
		includes: make(map[string][]IncludeRef, len(files)),
		incbins:  make(map[string][]IncludeRef),
		before:   before,
		after:    after,
		moved:    moved,
	}
	all := make(map[string]bool, len(files)) // the sources with a directive
	for id, src := range files {
		r.includes[id] = ExtractIncludes(id, src, assembler)
		r.incbins[id] = ExtractIncbins(id, src, assembler)
		if len(r.includes[id])+len(r.incbins[id]) > 0 {
			all[id] = true
		}
	}

	// The sources that no other one includes are the main ones. The rest is
	// left for files that only include each other.
	sources := slices.Sorted(maps.Keys(all))
	walk := func(main string, visit func(dirs []string, id, target, found string)) {
		dirs := append(buildSearchDirs(main, includeDirs), flagDirs...)
		r.walk(dirs, main, make(map[string]bool), visit)
	}
	included := make(map[string]bool)
	for _, id := range sources {
		walk(id, func(_ []string, from, target, found string) {
			// An incbin does not make its file part of another source.
			if found != from && slices.ContainsFunc(r.includes[from], func(ref IncludeRef) bool { return ref.Target == target }) {
				included[found] = true
			}
		})
	}
	uses := make(map[directive][]use)
	for _, wantIncluded := range []bool{false, true} {
		pass := make(map[directive][]use)
		for _, main := range sources {
			if included[main] != wantIncluded {
				continue
			}
			newDirs := []string{path.Dir(moved(main)), "."}
			for _, dir := range includeDirs {
				newDirs = append(newDirs, moved(path.Clean(dir)))
			}
			newDirs = append(newDirs, flagDirs...)
			walk(main, func(dirs []string, id, target, found string) {
				d := directive{id, target}
				// An included file is no main source where one reaches the line.
				if _, done := uses[d]; done {
					return
				}
				if n := len(pass[d]); n == 0 || pass[d][n-1].main != moved(main) {
					pass[d] = append(pass[d], r.use(dirs, newDirs, main, target, found))
				}
			})
		}
		maps.Copy(uses, pass)
	}

	edits := make(map[string]map[string]string)
	var skipped []SkippedInclude
	for d, u := range uses {
		id := moved(d.source)
		to, ok := r.settle(d.target, u)
		switch {
		case !ok:
			reason := skipReason(u)
			for _, ref := range slices.Concat(r.includes[d.source], r.incbins[d.source]) {
				if ref.Target == d.target {
					skipped = append(skipped, SkippedInclude{id, ref.Line, d.target, reason})
				}
			}
		case to != d.target:
			if edits[id] == nil {
				edits[id] = make(map[string]string)
			}
			edits[id][d.target] = to
		}
	}
	slices.SortFunc(skipped, func(a, b SkippedInclude) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Target, b.Target))
	})
	return edits, skipped
}

type relocation struct {
	includes, incbins map[string][]IncludeRef // by source
	before, after     func(string) bool
	moved             func(string) string
}

// directive is a target as written in a source.
type directive struct{ source, target string }

// use is what the build of one main source needs of a directive.
type use struct {
	main    string   // its path after the move
	newDirs []string // the folders it searches then
	want    string   // the file the directive has to name
	to      []string // the targets that do so, the preferred one first
}

// walk calls visit for every directive that a build searching dirs reads from
// source id on.
func (r *relocation) walk(dirs []string, id string, seen map[string]bool, visit func(dirs []string, id, target, found string)) {
	if seen[id] {
		return
	}
	seen[id] = true
	for _, ref := range r.includes[id] {
		if found, _ := findInclude(r.before, dirs, ref.Target); found != "" {
			visit(dirs, id, ref.Target, found)
			r.walk(dirs, found, seen, visit)
		}
	}
	for _, ref := range r.incbins[id] {
		if found, _ := findInclude(r.before, dirs, ref.Target); found != "" {
			visit(dirs, id, ref.Target, found)
		}
	}
}

// use says what target, which named the file found, becomes for the build of
// main.
func (r *relocation) use(dirs, newDirs []string, main, target, found string) use {
	u := use{main: r.moved(main), newDirs: newDirs, want: r.moved(found)}
	if r.names(u, target) {
		u.to = []string{target}
		return u
	}
	if strings.ContainsAny(u.want, "\"'`\\\r\n") {
		return u
	}
	// Keep the target relative to the folder it was found in, unless another
	// file would be found first that way.
	_, base := findInclude(r.before, dirs, target)
	for _, dir := range append([]string{newDirs[base]}, newDirs...) {
		rel, err := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(u.want))
		if err != nil {
			continue
		}
		if rel = filepath.ToSlash(rel); r.names(u, rel) {
			u.to = append(u.to, rel)
		}
	}
	return u
}

// names reports whether target names the file that u wants.
func (r *relocation) names(u use, target string) bool {
	found, _ := findInclude(r.after, u.newDirs, target)
	return found == u.want
}

// settle returns a target that serves every use, preferring the one as written.
func (r *relocation) settle(target string, uses []use) (string, bool) {
	candidates := []string{target}
	for _, u := range uses {
		candidates = append(candidates, u.to...)
	}
	for _, c := range candidates {
		if !slices.ContainsFunc(uses, func(u use) bool { return !r.names(u, c) }) {
			return c, true
		}
	}
	return "", false
}

// skipReason says why settle found no target for uses.
func skipReason(uses []use) string {
	if !slices.ContainsFunc(uses, func(u use) bool { return len(u.to) > 0 }) {
		return "the file moved to a path that cannot be written in quotes"
	}
	needs := make([]string, len(uses))
	for i, u := range uses {
		if len(u.to) == 0 {
			needs[i] = u.main + " has no way to name " + u.want
		} else {
			needs[i] = u.main + " needs " + strconv.Quote(u.to[0])
		}
	}
	return strings.Join(needs, ", ")
}

// The quoted path of an incbin directive, after any labels. NASM takes a label
// without ':' and three kinds of quotes, GAS only '"'. A path with a '\' is left
// alone.
var (
	gasIncbin  = regexp.MustCompile(`(?i)^\s*(?:[^\s:"']+\s*:\s*)*\.incbin\s*"([^"\\]+)"`)
	nasmIncbin = regexp.MustCompile("(?i)^\\s*(?:[^\\s:\"'`]+(?:\\s*:\\s*|\\s+))?incbin\\s*(?:\"([^\"]+)\"|'([^']+)'|`([^`\\\\]+)`)")
)

// ExtractIncbins is ExtractIncludes for `.incbin` and `incbin`. Their files are
// not sources, so the symbol index must not get them.
func ExtractIncbins(docID, src, assembler string) []IncludeRef {
	rules := dialectOf(assembler, docID)
	var res []*regexp.Regexp
	if rules != dialectNASM {
		res = append(res, gasIncbin)
	}
	if rules != dialectGAS {
		res = append(res, nasmIncbin)
	}
	var refs []IncludeRef
	for ln, st := range statements(rules, src) {
		for _, re := range res {
			m := re.FindStringSubmatchIndex(st.code)
			for i := 2; i < len(m); i += 2 {
				if m[i] < 0 {
					continue
				}
				col := st.col + utf8.RuneCountInString(st.code[:m[i]])
				target := st.code[m[i]:m[i+1]]
				line, runeCol, _ := ln.at(col)
				refs = append(refs, IncludeRef{
					DocID:  docID,
					Target: target,
					Line:   line,
					Col:    runeCol,
					Start:  ln.start + col,
					End:    ln.start + col + utf8.RuneCountInString(target),
				})
			}
			if m != nil {
				break
			}
		}
	}
	return refs
}

// The start of an include or incbin directive, after any labels.
var (
	gasFileDirective  = regexp.MustCompile(`(?i)(?:^|[\s:])\.(?:include|incbin)\b`)
	nasmFileDirective = regexp.MustCompile(`(?i)(?:^|[\s:])(?:%include|incbin)\b`)
)

// UnnamedDirective is an include or incbin directive whose file cannot be told
// from its text.
type UnnamedDirective struct {
	Line int    // 1-based
	Text string // the statement, trimmed
}

// UnnamedDirectives returns the include and incbin directives of src that
// ExtractIncludes and ExtractIncbins get no file name from: the name is built by
// a macro, or written with a '\' escape, or the directive is in a form they do
// not read, such as `times 2 incbin`.
func UnnamedDirectives(docID, src, assembler string) []UnnamedDirective {
	rules := dialectOf(assembler, docID)
	var res []*regexp.Regexp
	if rules != dialectNASM {
		res = append(res, gasFileDirective)
	}
	if rules != dialectGAS {
		res = append(res, nasmFileDirective)
	}
	named := slices.Concat(ExtractIncludes(docID, src, assembler), ExtractIncbins(docID, src, assembler))
	// Escapes are part of a GAS name, not of a NASM "..." one.
	named = slices.DeleteFunc(named, func(ref IncludeRef) bool {
		return rules != dialectNASM && strings.Contains(ref.Target, `\`)
	})
	var out []UnnamedDirective
	for ln, st := range statements(rules, src) {
		if !slices.ContainsFunc(res, func(re *regexp.Regexp) bool { return outsideLiteral(rules, re, st.code) }) {
			continue
		}
		from := ln.start + st.col
		to := from + utf8.RuneCountInString(st.code)
		if !slices.ContainsFunc(named, func(ref IncludeRef) bool { return ref.Start >= from && ref.Start < to }) {
			line, _, _ := ln.at(st.col + utf8.RuneCountInString(st.code) - utf8.RuneCountInString(strings.TrimLeft(st.code, " \t\r\n")))
			out = append(out, UnnamedDirective{Line: line, Text: strings.TrimSpace(st.code)})
		}
	}
	return out
}

// outsideLiteral reports whether re matches code outside its literals.
func outsideLiteral(rules dialect, re *regexp.Regexp, code string) bool {
	for _, m := range re.FindAllStringIndex(code, -1) {
		q := quoteScanner{rules: rules}
		// The match starts with the character before the directive.
		for _, r := range code[:m[0]] {
			q.quoted(r)
		}
		if q.quote == 0 {
			return true
		}
	}
	return false
}

// SearchPaths returns every workspace path at which the build of main looks for
// target, the preferred one first. A missing file can appear there later.
func SearchPaths(main string, includeDirs []string, target string) []string {
	dirs := buildSearchDirs(main, includeDirs)
	for i, dir := range dirs {
		dirs[i] = path.Join(dir, target)
	}
	return dirs
}

// buildSearchDirs returns the workspace folders in which the build of main looks
// for every included file, in order: the folder of main, the root and
// includeDirs. No assembler looks in the folder of the including file.
func buildSearchDirs(main string, includeDirs []string) []string {
	return append([]string{path.Dir(main), "."}, includeDirs...)
}

// findInclude returns the first path for which exists holds that target names in
// dirs, and the index of its folder, or "".
func findInclude(exists func(string) bool, dirs []string, target string) (string, int) {
	if path.IsAbs(target) {
		return "", 0
	}
	for i, dir := range dirs {
		if p := path.Join(dir, target); exists(p) {
			return p, i
		}
	}
	return "", 0
}

// RewriteIncludes replaces the targets of the include and incbin directives in
// src that are keys of targets by their values and returns how many it
// replaced. assembler decides how src is read, as in ExtractIncludes.
func RewriteIncludes(docID, src, assembler string, targets map[string]string) (string, int) {
	var edits []textEdit
	for _, inc := range slices.Concat(ExtractIncludes(docID, src, assembler), ExtractIncbins(docID, src, assembler)) {
		if to := targets[inc.Target]; to != "" {
			edits = append(edits, textEdit{inc.Start, inc.End, to})
		}
	}
	return applyEdits(src, edits), len(edits)
}
