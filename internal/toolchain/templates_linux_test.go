package toolchain_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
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
			require.True(t, ok, "TemplateByID(%q) not found", tc.id)
			require.Contains(t, tpl.Source, "type instructions below this line", "template %q missing scratch marker line", tc.id)
			br, err := tc.backend.Build(t.Context(), toolchain.BuildRequest{
				Source: tpl.Source,
			})
			if br != nil {
				t.Cleanup(func() { _ = br.Cleanup() })
			}
			require.NoError(t, err, "Build(%q) failed", tc.id)
			rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
			require.NoError(t, err, "Run(%q) failed", tc.id)
			require.False(t, rr.TimedOut, "Run(%q) timed out", tc.id)
			require.Equal(t, 0, rr.ExitCode, "ExitCode(%q)", tc.id)
		})
	}
}

func TestBeginnerLintSilentOnShippedCode(t *testing.T) {
	for _, tpl := range toolchain.Templates() {
		t.Run("template/"+tpl.ID, func(t *testing.T) {
			idx := lang.BuildWorkspaceIndex(map[string]string{tpl.DefaultFile: tpl.Source}, []string{tpl.DefaultFile}, string(tpl.Kind))
			got := idx.BeginnerMistakes(tpl.DefaultFile)
			require.Empty(t, got, "template %q produced beginner mistakes: %+v", tpl.ID, got)
			got = idx.ClangMemoryConstants(tpl.DefaultFile)
			require.Empty(t, got, "template %q would misbehave with Clang: %+v", tpl.ID, got)
		})
	}
	matches, err := filepath.Glob(filepath.Join("..", "tutorial", "builtin", "first-steps", "*", "gas", "solution", "main.s"))
	require.NoError(t, err, "glob solutions")
	require.NotEmpty(t, matches, "found no first-steps lesson solution main.s files")
	for _, path := range matches {
		t.Run("solution/"+filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path)))), func(t *testing.T) {
			data, err := os.ReadFile(path)
			require.NoError(t, err, "read %s", path)
			idx := lang.BuildWorkspaceIndex(map[string]string{"main.s": string(data)}, []string{"main.s"}, "gas")
			got := idx.BeginnerMistakes("main.s")
			require.Empty(t, got, "solution %s produced beginner mistakes: %+v", path, got)
		})
	}
}
