package toolchain_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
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
		if err != nil {
			t.Fatal(err)
		}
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
		if err := os.WriteFile(filepath.Join(dir, "main.asm"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd = exec.Command("nasm", "-f", "elf64", "-I", "io64/", "-o", "main.o", "main.asm")
	} else {
		if err := os.WriteFile(filepath.Join(dir, "main.s"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd = exec.Command("as", "--64", "-I", "io64/", "-o", "main.o", "main.s")
	}
	cmd.Dir = dir
	if err := os.Symlink(mustAbs(t, "io64"), filepath.Join(dir, "io64")); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s cannot assemble this source on its own: %v\n%s", kind, err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "main.o"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// TestFormatKeepsTheProgram assembles every shipped source before and after
// Format Document and compares the object files: formatting must not change
// what the assembler emits.
func TestFormatKeepsTheProgram(t *testing.T) {
	for _, s := range shippedSources(t) {
		for _, soft := range []bool{true, false} {
			formatted := lang.FormatSource(s.src, lang.FormatOptions{TabWidth: 4, SoftTabs: soft, NASM: s.kind == toolchain.KindNASM})
			if string(object(t, s.kind, s.src)) != string(object(t, s.kind, formatted)) {
				t.Errorf("%s (soft tabs %v): formatting changed the assembled program:\n%s", s.name, soft, formatted)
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
		formatted := lang.FormatSource(tpl.Source, lang.FormatOptions{TabWidth: 4, NASM: tpl.Kind == toolchain.KindNASM})
		br, err := backend.Build(t.Context(), toolchain.BuildRequest{Source: formatted, LinkLibc: tpl.LinkLibc})
		if err != nil {
			t.Fatalf("%s: Build: %v\n%s", tpl.ID, err, br.BuildLog)
		}
		t.Cleanup(func() { _ = br.Cleanup() })
		lst, err := os.ReadFile(br.ListingPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := toolchain.ParseListing(tpl.Kind, string(lst), formatted); len(got) == 0 {
			t.Errorf("%s: no listing bytes for the formatted source:\n%s", tpl.ID, lst)
		}
	}
}

// TestShippedTemplatesLintClean checks that the starter templates draw no
// unreferenced-label warnings.
func TestShippedTemplatesLintClean(t *testing.T) {
	for _, tpl := range toolchain.Templates() {
		idx := lang.BuildWorkspaceIndex(map[string]string{"main": tpl.Source}, nil)
		if got := idx.UnreferencedLabels("main"); len(got) != 0 {
			t.Errorf("%s: unexpected unreferenced labels %+v", tpl.ID, got)
		}
	}
}
