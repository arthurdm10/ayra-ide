package lang

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// BenchmarkBeginnerMistakes lints 50,000 lines, with and without system calls.
// The lint runs on every build and while typing.
func BenchmarkBeginnerMistakes(b *testing.B) {
	blocks := map[string]string{
		"syscalls": "f%d:\n mov rcx, 10\n.again:\n mov eax, 1\n mov edi, 1\n syscall\n test rax, rax\n js .fail\n dec rbx\n jnz .again\n.fail:\n ret\n",
		"plain":    "f%d:\n mov rcx, 10\n.again:\n mov eax, 1\n mov edi, 1\n add rax, rcx\n test rax, rax\n js .fail\n dec rbx\n jnz .again\n.fail:\n ret\n",
		"one path": "f%d:\n mov eax, 1\n syscall\n add rax, rdx\n add rax, rdx\n add rax, rdx\n add rax, rdx\n add rax, rdx\n add rax, rdx\n add rax, rdx\n add rax, rdx\n jmp f%[1]d\n",
	}
	for _, name := range []string{"syscalls", "plain", "one path"} {
		b.Run(name, func(b *testing.B) {
			var src strings.Builder
			lines := strings.Count(blocks[name], "\n")
			for i := range 50_000 / lines {
				fmt.Fprintf(&src, blocks[name], i)
			}
			idx := BuildWorkspaceIndex(map[string]string{"a.asm": src.String()}, []string{"a.asm"}, "nasm")
			require.NotNil(b, idx)
			b.ReportAllocs()
			for b.Loop() {
				idx.BeginnerMistakes("a.asm")
			}
		})
	}
}
