package app

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseTraceColumns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in, expr string
		bits     int
	}{
		{"rcx", "(long)$rcx", 64},
		{"%RCX", "(long)$rcx", 64},
		{"eax", "(long)$rax&0xffffffff", 32},
		{"r8w", "(long)$r8&0xffff", 16},
		{"r8b", "(long)$r8&0xff", 8},
		{"ah", "(unsigned long)$rax>>8&0xff", 8},
		{"rip", "(long)$rip", 64},
		{"eflags", "$eflags&0xffffffff", 32},
		{"ZF", "$eflags>>6&1", 1},
		{"zf", "$eflags>>6&1", 1},
		{"CF", "$eflags>>0&1", 1},
		{"OF", "$eflags>>11&1", 1},
		{"[rsi]", "*(unsigned long*)((long)$rsi)", 64},
		{"[ rsi + rcx*8 - 8 ]", "*(unsigned long*)((long)$rsi+(long)$rcx*8-8)", 64},
		{"[8*rcx+arr]", "*(unsigned long*)(8*(long)$rcx+(long)&arr)", 64},
		{"[ecx+010]", "*(unsigned long*)(((long)$rcx&0xffffffff)+10)", 64},
		{"[0x402000]", "*(unsigned long*)(0x402000)", 64},
		{"dword ptr [arr+0x10]", "*(unsigned int*)((long)&arr+0x10)", 32},
		{"WORD [rsi]", "*(unsigned short*)((long)$rsi)", 16},
		{"byte [rel msg]", "*(unsigned char*)((long)&msg)", 8},
		{"[rip+arr]", "*(unsigned long*)((long)&arr)", 64},
		{"(%rsi)", "*(unsigned long*)((long)$rsi)", 64},
		{"-8(%rbp)", "*(unsigned long*)(-8+(long)$rbp)", 64},
		{"8(%rsi,%rcx,4)", "*(unsigned long*)(8+(long)$rsi+(long)$rcx*4)", 64},
		{"arr(,%rcx,8)", "*(unsigned long*)((long)&arr+(long)$rcx*8)", 64},
		{"arr(%rip)", "*(unsigned long*)((long)&arr)", 64},
		{"dword arr+4(%rip)", "*(unsigned int*)((long)&arr+4)", 32},
		{"&arr", "(long)&arr", 64},
		{"$rax * 2", "$rax * 2", 64},
	} {
		got, err := ParseTraceColumns(tc.in)
		if !assert.NoError(t, err, "ParseTraceColumns(%q)", tc.in) || !assert.Len(t, got, 1, "ParseTraceColumns(%q)", tc.in) {
			continue
		}
		assert.Equal(t, (TraceColumn{Text: tc.in, Expr: tc.expr, Bits: tc.bits}), got[0], "ParseTraceColumns(%q)", tc.in)
	}
}

func TestParseTraceColumnsSplits(t *testing.T) {
	t.Parallel()

	got, err := ParseTraceColumns("rcx, 8(%rsi,%rcx,4) , [rsi]")
	require.NoError(t, err)
	var texts []string
	for _, c := range got {
		texts = append(texts, c.Text)
	}
	want := []string{"rcx", "8(%rsi,%rcx,4)", "[rsi]"}
	assert.True(t, slices.Equal(texts, want), "columns = %q, want %q", texts, want)
}

func TestParseTraceColumnsRejects(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ in, want string }{
		{"", "at least one column"},
		{"  ", "at least one column"},
		{"rcx,,rax", "empty column"},
		{"rcx,", "empty column"},
		{"a1,a2", "write [a1] for its value or &a1 for its address"},
		{"xmm0", "registers up to 64 bits"},
		{"k1", "registers up to 64 bits"},
		{"fs", "registers up to 64 bits"},
		{"[xmm0]", "registers up to 64 bits"},
		{"[ax]", "32 or 64-bit register"},
		{"[.loop]", "local label"},
		{"&.loop", "local label"},
		{"[rsi*rcx]", "[rsi*rcx]"},
		{"[rsi*3]", "[rsi*3]"},
		{"[rsi+]", "[rsi+]"},
		{"[]", "[]"},
		{"[arr-rcx]", "[arr-rcx]"},
		{"[rsi", "missing"},
		{"dword rax", "dword rax"},
		{"8(%rsi,%rcx,3)", "8(%rsi,%rcx,3)"},
		{"$rax = 1", "must not assign"},
		{"$_siginfo", "must not use"},
		{`$_streq("a")`, "quotes"},
		{"($rax", "missing"},
		{"rax,rax,rax,rax,rax,rax,rax,rax,rax", "at most 8 columns"},
		{"rax\nrcx", "single line"},
	} {
		got, err := ParseTraceColumns(tc.in)
		if assert.Error(t, err, "ParseTraceColumns(%q) = %+v", tc.in, got) {
			assert.Contains(t, err.Error(), tc.want, "ParseTraceColumns(%q) = %+v", tc.in, got)
		}
	}
}
