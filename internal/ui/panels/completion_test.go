package panels

import (
	"testing"

	"asm-ide/internal/lang"
)

func TestInCommentSkipsEveryLiteral(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"db `;` ", false},
		{".ascii \"\\\";\" ", false},
		{"db 0 ; c", true},
	} {
		if got := lang.InComment(tc.line, ""); got != tc.want {
			t.Errorf("InComment(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}
