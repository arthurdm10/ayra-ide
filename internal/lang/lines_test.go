package lang

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNextInstructionLine(t *testing.T) {
	src := ".section .text\n_start:\n    # mov in a comment\n\n    mov rax, 5\nagain: dec rcx\n"
	for _, tc := range []struct {
		from, want int
		ok         bool
	}{
		{1, 5, true}, {2, 5, true}, {5, 5, true}, {6, 6, true}, {7, 0, false}, {0, 5, true},
	} {
		got, ok := NextInstructionLine(src, tc.from, "")
		assert.Equal(t, tc.want, got, "from %d", tc.from)
		assert.Equal(t, tc.ok, ok, "from %d", tc.from)
	}
}
