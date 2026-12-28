package ai

import (
	"strings"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

// The largest selection a preview accepts, packed with instructions.
func BenchmarkBuildPromptDense(b *testing.B) {
	const stmt = "mov rax,1;"
	lines := strings.TrimSuffix(strings.Repeat(strings.Repeat(stmt, 8)+"\n", MaxSourceLines), "\n")
	for name, src := range map[string]string{
		"100 lines": lines,
		"one line":  strings.Repeat(stmt, MaxSourceBytes/len(stmt)),
	} {
		b.Run(name, func(b *testing.B) {
			g := Grounding{Assembler: "gas", Syntax: lang.SyntaxIntel, File: "main.s", FirstLine: 1, Source: src}
			for b.Loop() {
				BuildPrompt(g)
			}
		})
	}
}
