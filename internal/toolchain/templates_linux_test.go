package toolchain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"asm-ide/internal/lang"
	"asm-ide/internal/toolchain"
)

func TestScratchTemplatesRun(t *testing.T) {
	cases := []struct {
		id      string
		backend toolchain.Backend
	}{
		{"gas-scratch", toolchain.GASBackend{}},
		{"nasm-scratch", toolchain.NASMBackend{}},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			tpl, ok := toolchain.TemplateByID(tc.id)
			if !ok {
				t.Fatalf("TemplateByID(%q) not found", tc.id)
			}
			if !strings.Contains(tpl.Source, "type instructions below this line") {
				t.Fatalf("template %q missing scratch marker line", tc.id)
			}
			br, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{
				Source: tpl.Source,
			})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			if err != nil {
				t.Fatalf("Build(%q) failed: %v", tc.id, err)
			}
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			if err != nil {
				t.Fatalf("Run(%q) failed: %v", tc.id, err)
			}
			if rr.TimedOut {
				t.Fatalf("Run(%q) timed out", tc.id)
			}
			if rr.ExitCode != 0 {
				t.Fatalf("ExitCode(%q) = %d, want 0", tc.id, rr.ExitCode)
			}
		})
	}
}

func TestBeginnerLintSilentOnShippedCode(t *testing.T) {
	for _, tpl := range toolchain.Templates() {
		t.Run("template/"+tpl.ID, func(t *testing.T) {
			idx := lang.BuildWorkspaceIndex(map[string]string{tpl.DefaultFile: tpl.Source}, []string{tpl.DefaultFile}, string(tpl.Kind))
			if got := idx.BeginnerMistakes(tpl.DefaultFile); len(got) > 0 {
				t.Fatalf("template %q produced beginner mistakes: %+v", tpl.ID, got)
			}
			if got := idx.ClangMemoryConstants(tpl.DefaultFile); len(got) > 0 {
				t.Fatalf("template %q would misbehave with Clang: %+v", tpl.ID, got)
			}
		})
	}
	matches, err := filepath.Glob(filepath.Join("..", "tutorial", "builtin", "first-steps", "*", "gas", "solution", "main.s"))
	if err != nil {
		t.Fatalf("glob solutions: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("found no first-steps lesson solution main.s files")
	}
	for _, path := range matches {
		t.Run("solution/"+filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path)))), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": string(data)}, []string{"main.s"}, "gas")
			if got := idx.BeginnerMistakes("main.s"); len(got) > 0 {
				t.Fatalf("solution %s produced beginner mistakes: %+v", path, got)
			}
		})
	}
}
