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
	const gas = `_start:
    call sum
    imul rax, 3
sum: xor eax, eax
.loop:
1:  add rax, rdi     # div: only a comment
    dec rdi
    jnz 1b
.Ldone:
    ret
other:
    mul rdi
`
	nasm := strings.NewReplacer("#", ";", "1:  ", ".in: ", "1b", ".in", ".Ldone", ".done").Replace(gas)
	for assembler, src := range map[string]string{"gas": gas, "nasm": nasm} {
		for _, tc := range []struct {
			mnemonic, label string
			negate, want    bool
		}{
			{"xor", "sum", false, true}, // beside the label
			{"add", "sum", false, true},
			{"RET", "sum", false, true}, // after every kind of local label
			{"imul", "sum", false, false},
			{"mul", "sum", false, false},
			{"div", "sum", false, false},
			{"mul", "other", false, true}, // the last function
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
