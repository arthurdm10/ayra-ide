package tutorial

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEvaluate(t *testing.T) {
	src := "_start:\n    mov rax, 1 # @m\n    dec rcx # @loop\n    jnz _start\n    # imul ignored in comment\n    syscall\n"
	srcWithImul := src + "    imul rax, rbx\n"
	shifted := "\n" + src

	step := Step{
		ID: "s",
		Objectives: []Objective{
			{ID: "b", Check: Check{Kind: "builds"}},
			{ID: "u", Check: Check{Kind: "source_uses", Mnemonic: "imul"}},
			{ID: "un", Check: Check{Kind: "source_uses", Mnemonic: "imul", Negate: true}},
			{ID: "t", Check: Check{Kind: "tests_pass"}},
			{ID: "bp", Check: Check{Kind: "breakpoint_at", Anchor: &Anchor{Marker: "@loop"}}},
			{ID: "st", Check: Check{Kind: "stopped_at", Anchor: &Anchor{Marker: "@loop"}}},
			{ID: "sc", Check: Check{Kind: "stopped_at", Anchor: &Anchor{Marker: "@m"}, Signal: "SIGSEGV"}},
			{ID: "ex", Check: Check{Kind: "stopped_expr", Anchor: &Anchor{Marker: "@loop"}, Expr: "$rcx == 0"}},
			{ID: "pr", Check: Check{Kind: "predict", AskAt: &Anchor{Marker: "@m"}, Answer: "value", Expr: "$rax", Prompt: "?"}},
		},
	}

	cases := []struct {
		name   string
		in     Inputs
		passed map[string]bool
		want   []string
	}{
		{
			name: "builds unbuilt fails",
			in:   Inputs{EntryFile: "main.s", Built: false, BuildOK: true},
			want: nil,
		},
		{
			name: "builds ok passes and source_uses negated passes",
			in:   Inputs{EntryFile: "main.s", Built: true, BuildOK: true, BuiltSource: src},
			want: []string{"b", "un"},
		},
		{
			name: "source_uses ignores comment and passes with imul",
			in:   Inputs{EntryFile: "main.s", Built: true, BuildOK: true, BuiltSource: srcWithImul},
			want: []string{"b", "u"},
		},
		{
			name: "tests_pass 0 of 0 fails",
			in:   Inputs{EntryFile: "main.s", TestsPassed: 0, TestsTotal: 0},
			want: nil,
		},
		{
			name: "tests_pass 2 of 3 fails",
			in:   Inputs{EntryFile: "main.s", TestsPassed: 2, TestsTotal: 3},
			want: nil,
		},
		{
			name: "tests_pass 3 of 3 passes",
			in:   Inputs{EntryFile: "main.s", TestsPassed: 3, TestsTotal: 3},
			want: []string{"t"},
		},
		{
			name: "breakpoint_at follows marker after line insertion",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": shifted}, Breakpoints: map[string][]int{"main.s": {4}}},
			want: []string{"bp"},
		},
		{
			name: "stopped_at ordinary stop fails signal check",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 2, Signal: ""},
			want: nil,
		},
		{
			name: "stopped_at with SIGSEGV passes",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 2, Signal: "SIGSEGV"},
			want: []string{"sc"},
		},
		{
			name: "stopped_at and stopped_expr fail when not stopped",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: false, StopDoc: "main.s", StopLine: 3, Values: map[string]uint64{"$rcx == 0": 1}},
			want: nil,
		},
		{
			name: "stopped_expr fails when absent",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 3},
			want: []string{"st"},
		},
		{
			name: "stopped_expr fails when zero",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 3, Values: map[string]uint64{"$rcx == 0": 0}},
			want: []string{"st"},
		},
		{
			name: "stopped_expr fails off anchor",
			in:   Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 2, Values: map[string]uint64{"$rcx == 0": 1}},
			want: nil,
		},
		{
			name:   "stopped_expr passes and already passed skipped",
			in:     Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 3, Values: map[string]uint64{"$rcx == 0": 1}},
			passed: map[string]bool{"st": true},
			want:   []string{"ex"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Evaluate(step, tc.in, tc.passed)
			require.True(t, slices.Equal(got, tc.want), "got %v, want %v", got, tc.want)
		})
	}
}

func TestSourceUsesInLabel(t *testing.T) {
	const gas = `.globl sum, _start
.text
sum: xor eax, eax
    test rdi, rdi
    jz sum_done
next_number:
1:  add rax, rdi     # div: only a comment; call sum_done
.loop:
    dec rdi
    jnz next_number
sum_done:
    ret
helper:
    mul rdi
    leave
.text
shown:
    neg rax
    ret
_start:
    call sum
    call helper
    imul rax, 3
last:
    cqo
.data
text: .ascii "call next_number"
.text
again:
    bswap rax
`
	nasm := strings.NewReplacer("#", ";", ".globl", "global", "1:  ", "", ".text\n", "section .text\n",
		".data", "section .data", ".ascii", "db").Replace(gas)
	for assembler, src := range map[string]string{"gas": gas, "nasm": nasm} {
		for _, tc := range []struct {
			mnemonic, label string
			negate, want    bool
		}{
			{"xor", "sum", false, true},  // beside the label
			{"dec", "sum", false, true},  // after an inner label and a local one
			{"RET", "sum", false, true},  // after a label named only in a comment and a string
			{"mul", "sum", false, false}, // in a helper that is called
			{"imul", "sum", false, false},
			{"div", "sum", false, false},
			{"neg", "helper", false, true},   // the same section again is no change
			{"imul", "helper", false, false}, // _start
			{"cqo", "_start", false, true},
			{"bswap", "_start", false, false}, // past the data
			{"bswap", "again", false, true},   // up to the end of the file
			{"mul", "sum", true, true},
			{"add", "sum", true, false},
			{"add", "gone", false, false},
			{"add", "gone", true, false}, // no function to judge yet
			{"mul", "", false, true},
		} {
			c := Check{Kind: "source_uses", Mnemonic: tc.mnemonic, InLabel: tc.label, Negate: tc.negate}
			in := Inputs{Assembler: assembler, Built: true, BuiltSource: src}
			assert.Equal(t, tc.want, checkPasses(c, in), "%s: %+v", assembler, tc)
		}
	}
}

// _start is a function without being called or declared, and a C function that
// is only declared global is one too.
func TestFunctionBodyEnds(t *testing.T) {
	for src, assembler := range map[string]string{
		"f:\n  nop\n_start:\n  hlt\n":                                   "gas",
		"f:\n  nop\nmain:\n  hlt\n.global main\n":                       "gas",
		"f:\n  nop\ng:\n  hlt\n  callq g@PLT\n":                         "gas",
		"f:\n  nop\ng:\n  hlt\n.global a /* , x */, g\n":                "gas",
		"f:\n  nop\n.section .data\n  .quad 1\n.section .text\n  hlt\n": "gas",
		"f:\n  nop\n_start:\n  hlt\n ":                                  "nasm",
		"f:\n  nop\ng:\n  hlt\n  call near g\n":                         "nasm",
		"f:\n  nop\ng:\n  hlt\nglobal a, g:function\n":                  "nasm",
		"f:\n  nop\ng:\n  hlt\n[global g]\n":                            "nasm",
	} {
		in := Inputs{Assembler: assembler, Built: true, BuiltSource: src}
		assert.True(t, checkPasses(Check{Kind: "source_uses", Mnemonic: "nop", InLabel: "f"}, in), src)
		assert.False(t, checkPasses(Check{Kind: "source_uses", Mnemonic: "hlt", InLabel: "f"}, in), src)
	}
}

// Flags after a section's name do not make it another section.
func TestFunctionBodySectionFlags(t *testing.T) {
	for src, assembler := range map[string]string{
		".section .text,\"ax\",@progbits\nf:\n  nop\n.text\n  hlt\n": "gas",
		".text\nf:\n  nop\n.section .text, \"ax\"\n  hlt\n":          "gas",
		"section .text align=16\nf:\n  nop\nsection .text\n  hlt\n":  "nasm",
	} {
		in := Inputs{Assembler: assembler, Built: true, BuiltSource: src}
		assert.True(t, checkPasses(Check{Kind: "source_uses", Mnemonic: "hlt", InLabel: "f"}, in), src)
		assert.False(t, checkPasses(Check{Kind: "source_uses", Mnemonic: "hlt", InLabel: "f", Negate: true}, in), src)
	}
}

func TestFunctionBodyInLessons(t *testing.T) {
	_, lessons, err := LoadEmbedded()
	require.NoError(t, err)
	checked := 0
	for _, tc := range []struct{ dir, label, last, next string }{
		{"01-stack-room", "distinct", "seen_before", "fill_stack"},
		{"05-armstrong", "power", "power_done", "armstrong"},
		{"06-brackets", "balanced", "balanced_done", "read_line"},
		{"04-arguments", "parse", "parse_done", "print_text"},
		{"06-rotational-cipher", "_start", "finished", "rotate"},
		{"06-rotational-cipher", "rotate", "rotate_done", ""},
	} {
		for _, l := range lessons {
			if l.Dir != tc.dir {
				continue
			}
			for _, v := range l.Variants {
				checked++
				src := string(v.Solution[v.EntryFile])
				start, end, ok := functionBody(v.EntryFile, src, tc.label, v.Syntax)
				require.True(t, ok, "%s %s", tc.dir, v.Syntax)
				runes := []rune(src)
				body := string(runes[start:min(end, len(runes))])
				assert.Contains(t, body, "\n"+tc.last+":", "%s %s", tc.dir, v.Syntax)
				if tc.next != "" {
					assert.True(t, strings.HasPrefix(string(runes[end:]), tc.next+":"), "%s %s", tc.dir, v.Syntax)
				}
			}
		}
	}
	assert.Equal(t, 12, checked)
}

func TestExprs(t *testing.T) {
	src := "_start:\n    mov rax, 1 # @m\n    dec rcx # @loop\n"
	step := Step{
		Objectives: []Objective{
			{ID: "e1", Check: Check{Kind: "stopped_expr", Anchor: &Anchor{Marker: "@loop"}, Expr: "$rcx == 0"}},
			{ID: "e2", Check: Check{Kind: "stopped_expr", Expr: "$rax == 1"}},
			{ID: "p1", Check: Check{Kind: "predict", Answer: "value", Expr: "$rbx", AskAt: &Anchor{Marker: "@m"}, RevealAt: &Anchor{Marker: "@loop"}}},
		},
	}
	in := Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 3}
	got := Exprs(step, in, nil, "p1")
	want := []string{"$rcx == 0", "$rax == 1", "$rbx"}
	require.True(t, slices.Equal(got, want), "Exprs = %v, want %v", got, want)
	for _, kind := range []string{"uint", "float"} {
		step.Objectives[2].Check.Answer = kind
		assert.Equal(t, want, Exprs(step, in, nil, "p1"), kind)
	}
}
