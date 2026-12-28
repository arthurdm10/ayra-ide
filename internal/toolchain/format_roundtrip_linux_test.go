package toolchain_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

type shipped struct {
	name string
	kind toolchain.Kind
	src  string
}

func shippedSources(t *testing.T) []shipped {
	t.Helper()
	var out []shipped
	for _, tpl := range toolchain.Templates() {
		out = append(out, shipped{tpl.ID, tpl.Kind, tpl.Source})
	}
	for name, kind := range map[string]toolchain.Kind{"io64/io64.inc": toolchain.KindNASM, "io64/io64.s": toolchain.KindGAS} {
		b, err := os.ReadFile(name)
		require.NoError(t, err)
		src := string(b)
		if kind == toolchain.KindGAS {
			src = ".intel_syntax noprefix\n" + src // the include expects its includer to set the syntax
		}
		out = append(out, shipped{name, kind, src})
	}
	return out
}

// object assembles src as main.s / main.asm in a fresh directory, without
// debug info, and returns the object file bytes.
func object(t *testing.T, kind toolchain.Kind, src string) []byte {
	t.Helper()
	dir := t.TempDir()
	var cmd *exec.Cmd
	if kind == toolchain.KindNASM {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.asm"), []byte(src), 0o600))
		cmd = exec.Command("nasm", "-f", "elf64", "-I", "io64/", "-o", "main.o", "main.asm")
	} else {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600))
		cmd = exec.Command("as", "--64", "-I", "io64/", "-o", "main.o", "main.s")
		if kind == toolchain.KindClang {
			cmd = exec.Command("clang", "-c", "-o", "main.o", "main.s")
		}
	}
	cmd.Dir = dir
	require.NoError(t, os.Symlink(mustAbs(t, "io64"), filepath.Join(dir, "io64")))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s cannot assemble this source on its own: %s", kind, out)
	b, err := os.ReadFile(filepath.Join(dir, "main.o"))
	require.NoError(t, err)
	return b
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	require.NoError(t, err)
	return abs
}

// TestFormatKeepsTheProgram assembles every shipped source before and after
// Format Document and compares the object files: formatting must not change
// what the assembler emits.
func TestFormatKeepsTheProgram(t *testing.T) {
	for _, s := range shippedSources(t) {
		for _, soft := range []bool{true, false} {
			formatted := lang.FormatSource(s.src, lang.FormatOptions{TabWidth: 4, SoftTabs: soft, Assembler: string(s.kind), DocID: s.name})
			assert.Equal(t, string(object(t, s.kind, formatted)), string(object(t, s.kind, s.src)), "%s (soft tabs %v): formatting changed the assembled program:\n%s", s.name, soft, formatted)
		}
	}
}

// TestFormatKeepsWhatEachAssemblerReads is TestFormatKeepsTheProgram for text
// that the assemblers read differently: separators, comments and characters.
func TestFormatKeepsWhatEachAssemblerReads(t *testing.T) {
	gasAndClang := []string{
		"\tmov $1,%eax; mov $2,%ebx\n",
		"a:;nop;;b: nop ;  # c ; ret\n;nop\n",
		"\t.ascii \"a ;  b\" ; .byte 1 ,2\n",
		"/*\n * copy src,dst then\n * mov a,b\n */\nnop\n",
		"nop\n/* a\n ret; b */ hlt\n",
		"nop /* c,d */; ret /* e,f */ # g\n",
		"\tmov /* a,b */ $1,%eax /* c\n*/\n",
		"\tmov $1,/* a\n b */%eax\n",
		"\t.ascii \"/*\" ; nop # */\n",
		"\t.ascii \"a,b\n   c;  d,e\" ; .byte 1,2\n\tnop\n",
	}
	sources := map[toolchain.Kind][]string{
		toolchain.KindGAS: append([]string{
			"\t.byte ' \n\thlt\n",
			"\t.byte ' \t \n\thlt\n",
			"\t.byte ' ;.byte 1,'   # c\n",
			"\tmovb $';, %al; nop\n",
			"\tmovb $' ,%al\n",
			"/ a,b\n\tnop; / ret\n",
			"a: / b,c ; ret\n\tnop\n",
		}, gasAndClang...),
		toolchain.KindClang: append([]string{"\tnop // a,b ; ret\n"}, gasAndClang...),
		toolchain.KindNASM: {
			"bits 64\n\tmov eax,10 // 3\n",
			"bits 64\n%define H #\n\tnop ; a,b ; ret\n",
			"\tdb '/*' , 1\n\tdb ' ;',2 ; */\n",
			"\tdb \"C:\\\", 1 ;\"\n",
			"\tnop ; a \\ \n\tret\n",
			"\tnop ; a \\\n\tret\n\thlt\n",
			"\tdb 'a\\\n   b;  c,d' , 1\n",
			"\tdb 1 , \\\n  2,3\n",
			"\tdb'a,b   c' , 1\n",
		},
	}
	for kind, srcs := range sources {
		if kind == toolchain.KindClang && !(toolchain.ClangBackend{}).Available() {
			t.Log("clang not available")
			continue
		}
		for _, src := range srcs {
			for _, in := range []string{src, strings.ReplaceAll(src, "\n", "\r\n")} {
				if kind == toolchain.KindGAS && in != src && strings.Contains(src, "' \n") {
					continue // GAS refuses the \r after the character
				}
				formatted := lang.FormatSource(in, lang.FormatOptions{TabWidth: 4, Assembler: string(kind)})
				assert.Equal(t, string(object(t, kind, formatted)), string(object(t, kind, in)), "%s: formatting changed what %q assembles to: %q", kind, in, formatted)
			}
		}
	}
}

// TestFormattedSourceStillGetsListingBytes builds formatted templates with the
// listing flags, with hard tabs, and checks the bytes still map to lines.
func TestFormattedSourceStillGetsListingBytes(t *testing.T) {
	for _, tpl := range toolchain.Templates() {
		backend := toolchain.Backend(toolchain.GASBackend{})
		if tpl.Kind == toolchain.KindNASM {
			backend = toolchain.NASMBackend{}
		}
		if !backend.Available() {
			t.Skipf("%s not available", tpl.Kind)
		}
		formatted := lang.FormatSource(tpl.Source, lang.FormatOptions{TabWidth: 4, Assembler: string(tpl.Kind)})
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: formatted, LinkLibc: tpl.LinkLibc})
		require.NoError(t, err, "%s: Build:\n%s", tpl.ID, br.BuildLog)
		t.Cleanup(func() { _ = br.Cleanup() })
		lst, err := os.ReadFile(br.ListingPath)
		require.NoError(t, err)
		assert.NotEmpty(t, toolchain.ParseListing(tpl.Kind, string(lst), "main", formatted, nil), "%s: no listing bytes for the formatted source:\n%s", tpl.ID, lst)
	}
}

// TestShippedTemplatesLintClean checks that the starter templates draw no
// unreferenced-label warnings.
func TestShippedTemplatesLintClean(t *testing.T) {
	for _, tpl := range toolchain.Templates() {
		idx := lang.BuildWorkspaceIndex(map[string]string{"main": tpl.Source}, nil, string(tpl.Kind))
		assert.Empty(t, idx.UnreferencedLabels("main"), "%s: unexpected unreferenced labels", tpl.ID)
	}
}
