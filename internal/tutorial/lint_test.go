package tutorial_test

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

const (
	pastEndWarning = "Execution continues past the last instruction; is an exit syscall or `ret` missing?"
	clobberWarning = "`syscall` overwrites rcx and r11; this reads the overwritten value."
)

// shownMistakes lists the build warnings that bundled code causes on purpose, as
// "place: message", with the reason.
var shownMistakes = map[string]string{
	"lost-across-call/gas/main.s:62: " + clobberWarning:    "the lesson teaches this warning: the learner finds the bug with it",
	"lost-across-call/nasm/main.asm:62: " + clobberWarning: "the lesson teaches this warning: the learner finds the bug with it",
}

// TestBundledCodeHasNoWarnings lints every program, page example, template and
// include that ships with the IDE, for each assembler that a learner can build it
// with. A warning there is either a false alarm or a mistake in the lesson.
func TestBundledCodeHasNoWarnings(t *testing.T) {
	assemblers := map[string][]string{"gas": {"gas", "clang"}, "nasm": {"nasm"}}
	seen := map[string]bool{}
	counts := map[string]int{}
	lint := func(kind, place string, files map[string]string, name, syntax string) {
		for _, assembler := range assemblers[syntax] {
			counts[kind+" "+assembler]++
			idx := lang.BuildWorkspaceIndex(files, slices.Sorted(maps.Keys(files)), assembler)
			for _, m := range idx.BeginnerMistakes(name) {
				// An example or an include is a part of a program, so it need not end
				// in an exit.
				if m.Message == pastEndWarning && (kind == "example" || path.Ext(name) == ".inc") {
					continue
				}
				key := fmt.Sprintf("%s/%s:%d: %s", place, name, m.Line, m.Message)
				seen[key] = true
				if shownMistakes[key] == "" {
					assert.Fail(t, "unexpected warning", "%s: %s\n%s", assembler, key, line(files[name], m.Line))
				}
			}
		}
	}

	_, lessons, err := tutorial.LoadEmbedded()
	require.NoError(t, err)
	for _, l := range lessons {
		for _, v := range l.Variants {
			place := l.ID + "/" + v.Syntax
			starter := sources(v.Files)
			solved := maps.Clone(starter)
			maps.Copy(solved, sources(v.Solution))
			for name := range starter {
				lint("starter", place, starter, name, v.Syntax)
			}
			for name := range sources(v.Solution) {
				lint("solution", place+"/solution", solved, name, v.Syntax)
			}
			for _, s := range v.Steps {
				for i, b := range s.Body {
					pre := ".intel_syntax noprefix\n"
					switch {
					case b.Lang == "asm" && v.Syntax == "nasm", b.Lang == "att" && v.Syntax == "gas":
						pre = "\n"
					case b.Lang != "asm":
						continue
					}
					lint("example", fmt.Sprintf("%s/%s/%d", place, s.ID, i), map[string]string{"example": pre + b.Text + "\n"}, "example", v.Syntax)
				}
			}
		}
	}
	for _, tpl := range toolchain.Templates() {
		lint("template", "template/"+tpl.ID, map[string]string{tpl.DefaultFile: tpl.Source}, tpl.DefaultFile, string(tpl.Kind))
	}
	for name, syntax := range map[string]string{"io64.s": "gas", "io64.inc": "nasm"} {
		src, ok := toolchain.BundledInclude(name)
		require.True(t, ok, name)
		lint("include", "include", map[string]string{name: src}, name, syntax)
	}

	for _, kind := range []string{"starter", "solution", "example", "template", "include"} {
		for _, assembler := range []string{"gas", "clang", "nasm"} {
			assert.NotZero(t, counts[kind+" "+assembler], "no %s was read for %s", kind, assembler)
		}
	}
	for key := range shownMistakes {
		assert.True(t, seen[key], "no longer a warning: %s", key)
	}
	t.Logf("linted: %v", counts)
}

// sources returns the assembly files among files.
func sources(files map[string][]byte) map[string]string {
	out := map[string]string{}
	for name, data := range files {
		switch path.Ext(name) {
		case ".s", ".asm", ".inc":
			out[name] = string(data)
		}
	}
	return out
}

func line(src string, n int) string {
	return strings.Split(src, "\n")[n-1]
}
