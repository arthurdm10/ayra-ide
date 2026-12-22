package panels

import "testing"

func TestInAsmCommentSkipsEveryLiteral(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"db `;` ", false},
		{".ascii \"\\\";\" ", false},
		{"db 0 ; c", true},
	} {
		if got := inAsmComment(tc.line, len([]rune(tc.line))); got != tc.want {
			t.Errorf("inAsmComment(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}
