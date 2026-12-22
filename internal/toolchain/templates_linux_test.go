package toolchain_test

import (
	"strings"
	"testing"
	"time"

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
