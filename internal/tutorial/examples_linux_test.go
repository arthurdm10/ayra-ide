package tutorial_test

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/tutorial"
)

// TestLessonExamplesAssemble runs every assembly example of every page through
// the assembler of its syntax, so a page cannot show a line that the learner's
// assembler rejects.
func TestLessonExamplesAssemble(t *testing.T) {
	_, lessons, err := tutorial.LoadEmbedded()
	require.NoError(t, err)
	type tool struct {
		cmd      []string
		ext, pre string
	}
	tools := map[string]tool{
		"gas": {[]string{"as", "-o", os.DevNull}, ".s", ".intel_syntax noprefix\n"},
		// NASM reads an unknown word alone on a line, such as the directive
		// .data, as a label and only warns.
		"nasm": {[]string{"nasm", "-w+error=label-orphan", "-f", "elf64", "-o", os.DevNull}, ".asm", "bits 64\ndefault rel\n"},
		// The AT&T lesson shows what compilers print; only GAS reads it.
		"att": {[]string{"as", "-o", os.DevNull}, ".s", ""},
	}
	for _, l := range lessons {
		for _, v := range l.Variants {
			names := lessonNames(v)
			for _, s := range v.Steps {
				for i, b := range s.Body {
					tl := tools[v.Syntax]
					switch {
					case b.Lang == "att" && v.Syntax == "gas":
						tl = tools["att"]
					case b.Lang != "asm":
						continue
					}
					t.Run(fmt.Sprintf("%s/%s/%s/%d", l.ID, v.Syntax, s.ID, i), func(t *testing.T) {
						file := filepath.Join(t.TempDir(), "example"+tl.ext)
						src := tl.pre + stubs(b.Text, names, v.Syntax) + b.Text + "\n"
						require.NoError(t, os.WriteFile(file, []byte(src), 0o644))
						args := slices.Concat(tl.cmd[1:], []string{file})
						out, err := exec.CommandContext(t.Context(), tl.cmd[0], args...).CombinedOutput()
						assert.NoError(t, err, "%s\n%s", b.Text, out)
					})
				}
			}
		}
	}
}

var externLine = regexp.MustCompile(`(?m)^\s*extern\s+(\w+)`)

// lessonNames lists what the lesson's own programs define or import: labels,
// constants and extern names. An example may use them without defining them.
func lessonNames(v tutorial.Variant) []string {
	var names []string
	for _, files := range []map[string][]byte{v.Files, v.Solution} {
		for name, data := range files {
			if ext := path.Ext(name); ext != ".s" && ext != ".asm" {
				continue
			}
			src := string(data)
			for _, sym := range lang.ExtractOutline(name, src, v.Syntax) {
				if sym.Kind == lang.SymbolLabel || sym.Kind == lang.SymbolEqu {
					names = append(names, sym.Name)
				}
			}
			for _, m := range externLine.FindAllStringSubmatch(src, -1) {
				names = append(names, m[1])
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// stubs defines, as empty labels, the names from the lesson's programs that
// block uses but does not define itself. It stubs only those: NASM reports
// "[rip + x]" and "byte ptr" as the undefined symbols rip and ptr, and they
// must stay errors.
func stubs(block string, names []string, syntax string) string {
	var own []string
	for _, sym := range lang.ExtractOutline("example", block, syntax) {
		own = append(own, sym.Name)
	}
	var b strings.Builder
	for _, name := range names {
		if slices.Contains(own, name) {
			continue
		}
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(block) {
			b.WriteString(name + ":\n")
		}
	}
	return b.String()
}
