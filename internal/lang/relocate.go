package lang

import (
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// RelocateIncludes returns the include directives that no longer name the same
// file once every workspace path p has become moved(p). The result maps the new
// path of a source to its changes, from the target as written to the target to
// write; that one is "" when the new path cannot be written between quotes.
//
// files holds the sources by workspace path and includeDirs the include_paths of
// the project, both as they were before the move. before and after report whether
// a path was a file then and is one now; they are asked about paths outside the
// workspace too, which start with "..". Targets are looked up the way a build does it: in the folder of the main
// source, whichever file holds the directive, then in the root, then in
// includeDirs. When main sources in different folders disagree about a file they
// share, the first one by path decides.
func RelocateIncludes(files map[string]string, includeDirs []string, assembler string, before, after func(string) bool, moved func(string) string) map[string]map[string]string {
	r := relocation{
		targets:  make(map[string][]string, len(files)),
		before:   before,
		after:    after,
		included: make(map[string]bool),
		decided:  make(map[string]map[string]string),
		moved:    moved,
	}
	for id, src := range files {
		for _, inc := range ExtractIncludes(id, src, assembler) {
			if !slices.Contains(r.targets[id], inc.Target) {
				r.targets[id] = append(r.targets[id], inc.Target)
			}
		}
	}

	// The sources that no other one includes are the main ones. The rest is
	// left for files that only include each other.
	sources := slices.Sorted(maps.Keys(r.targets))
	walk := func(main string, visit func(dirs []string, id, target, found string)) {
		dirs := append([]string{path.Dir(main), "."}, includeDirs...)
		r.walk(dirs, main, make(map[string]bool), visit)
	}
	for _, id := range sources {
		walk(id, func(_ []string, _, _, found string) {
			if found != id {
				r.included[found] = true
			}
		})
	}
	for _, wantIncluded := range []bool{false, true} {
		for _, id := range sources {
			if r.included[id] == wantIncluded {
				newDirs := []string{path.Dir(moved(id)), "."}
				for _, dir := range includeDirs {
					newDirs = append(newDirs, moved(path.Clean(dir)))
				}
				walk(id, func(dirs []string, id, target, found string) { r.decide(dirs, newDirs, id, target, found) })
			}
		}
	}

	edits := make(map[string]map[string]string)
	for id, targets := range r.decided {
		maps.DeleteFunc(targets, func(from, to string) bool { return from == to })
		if len(targets) > 0 {
			edits[moved(id)] = targets
		}
	}
	return edits
}

type relocation struct {
	targets       map[string][]string // by source, without duplicates
	before, after func(string) bool
	included      map[string]bool
	decided       map[string]map[string]string // by source, from old target to new
	moved         func(string) string
}

// walk calls visit for every include directive that a build searching dirs
// reads from source id on.
func (r *relocation) walk(dirs []string, id string, seen map[string]bool, visit func(dirs []string, id, target, found string)) {
	if seen[id] {
		return
	}
	seen[id] = true
	for _, target := range r.targets[id] {
		if found, _ := findInclude(r.before, dirs, target); found != "" {
			visit(dirs, id, target, found)
			r.walk(dirs, found, seen, visit)
		}
	}
}

// decide settles what target in source id, which named the file found, becomes.
func (r *relocation) decide(dirs, newDirs []string, id, target, found string) {
	if _, done := r.decided[id][target]; done {
		return
	}
	if r.decided[id] == nil {
		r.decided[id] = make(map[string]string)
	}
	want := r.moved(found)
	if now, _ := findInclude(r.after, newDirs, target); now == want {
		r.decided[id][target] = target
		return
	}
	r.decided[id][target] = ""
	if strings.ContainsAny(want, "\"'`\\\r\n") {
		return
	}
	// Keep the target relative to the folder it was found in, unless another
	// file would be found first that way.
	_, base := findInclude(r.before, dirs, target)
	for _, dir := range append([]string{newDirs[base]}, newDirs...) {
		rel, err := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(want))
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if now, _ := findInclude(r.after, newDirs, rel); now == want {
			r.decided[id][target] = rel
			return
		}
	}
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

// RewriteIncludes replaces the targets of the include directives in src that
// are keys of targets by their values, except by "", and returns how many it
// replaced. assembler decides how src is read, as in ExtractIncludes.
func RewriteIncludes(docID, src, assembler string, targets map[string]string) (string, int) {
	// Bytes that are not UTF-8 must survive, so src is cut and never converted.
	var out strings.Builder
	rest, at, n := src, 0, 0 // rest starts at rune at of src
	cut := func(end int) string {
		i := 0
		for ; at < end; at++ {
			_, size := utf8.DecodeRuneInString(rest[i:])
			i += size
		}
		head := rest[:i]
		rest = rest[i:]
		return head
	}
	for _, inc := range ExtractIncludes(docID, src, assembler) {
		if to := targets[inc.Target]; to != "" {
			out.WriteString(cut(inc.Start))
			out.WriteString(to)
			cut(inc.End)
			n++
		}
	}
	out.WriteString(rest)
	return out.String(), n
}
