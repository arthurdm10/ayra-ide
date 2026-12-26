package tutorial

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAnswer(t *testing.T) {
	valCheck := Check{Kind: "predict", Answer: "value"}
	for _, tc := range []struct{ in, want string }{
		{"42", "42"},
		{" 0x2A ", "42"},
		{"010", "10"},
		{"-1", "18446744073709551615"},
		{"0xffffffffffffffff", "18446744073709551615"},
		{"18446744073709551615", "18446744073709551615"},
	} {
		got, err := ParseAnswer(valCheck, tc.in)
		assert.NoError(t, err, "ParseAnswer(%q)", tc.in)
		assert.Equal(t, tc.want, got, "ParseAnswer(%q)", tc.in)
	}

	for _, bad := range []string{"", "abc", "1_000", "0x", "18446744073709551616", "-9223372036854775809", "1.5"} {
		got, err := ParseAnswer(valCheck, bad)
		assert.Error(t, err, "ParseAnswer(%q) succeeded with %q, want error", bad, got)
	}

	brCheck := Check{Kind: "predict", Answer: "branch"}
	for _, ok := range []string{"taken", "not taken"} {
		got, err := ParseAnswer(brCheck, ok)
		assert.NoError(t, err, "branch ParseAnswer")
		assert.Equal(t, ok, got, "branch ParseAnswer")
	}
	for _, bad := range []string{"", "yes", "Taken", "maybe"} {
		got, err := ParseAnswer(brCheck, bad)
		assert.Error(t, err, "branch ParseAnswer(%q) succeeded with %q, want error", bad, got)
	}
}

func TestAskAndReveal(t *testing.T) {
	src := "_start:\n    mov rax, 1 # @m\n    add rax, 2 # @add\n    jl _start # @j\n"
	step := Step{
		Objectives: []Objective{
			{ID: "p1", Check: Check{Kind: "predict", Answer: "value", Expr: "$rax", AskAt: &Anchor{Marker: "@m"}, RevealAt: &Anchor{Marker: "@add"}}},
			{ID: "p2", Check: Check{Kind: "predict", Answer: "value", Expr: "$rax", AskAt: &Anchor{Marker: "@add"}}},
			{ID: "p3", Check: Check{Kind: "predict", Answer: "branch", AskAt: &Anchor{Marker: "@j"}}},
		},
	}

	in := Inputs{EntryFile: "main.s", Text: map[string]string{"main.s": src}, Stopped: true, StopDoc: "main.s", StopLine: 2}
	o, ok := Ask(step, in, nil)
	require.True(t, ok, "Ask at @m = %v, %v; want p1", o.ID, ok)
	require.Equal(t, "p1", o.ID, "Ask at @m = %v, %v; want p1", o.ID, ok)
	_, ok = Reveal(step.Objectives[0], in)
	require.False(t, ok, "Reveal p1 at @m succeeded, want false")

	// Reveal p1 at @add.
	in.StopLine = 3
	in.Values = map[string]uint64{"$rax": 47}
	actual, ok := Reveal(step.Objectives[0], in)
	require.True(t, ok, "Reveal p1 at @add = %q, %v; want 47, true", actual, ok)
	require.Equal(t, "47", actual, "Reveal p1 at @add = %q, %v; want 47, true", actual, ok)
	// Missing value -> false.
	in.Values = nil
	_, ok = Reveal(step.Objectives[0], in)
	require.False(t, ok, "Reveal p1 without value succeeded, want false")
	// No reveal_at answers at any stop with value.
	in.StopLine = 2
	in.Values = map[string]uint64{"$rax": 5}
	actual, ok = Reveal(step.Objectives[1], in)
	require.True(t, ok, "Reveal p2 without reveal_at = %q, %v; want 5, true", actual, ok)
	require.Equal(t, "5", actual, "Reveal p2 without reveal_at = %q, %v; want 5, true", actual, ok)
	// Branch reveal.
	_, ok = Reveal(step.Objectives[2], in)
	require.False(t, ok, "Reveal p3 with nil Branch succeeded, want false")
	in.Branch = new(true)
	actual, ok = Reveal(step.Objectives[2], in)
	require.True(t, ok, "Reveal p3 taken = %q, %v; want taken, true", actual, ok)
	require.Equal(t, "taken", actual, "Reveal p3 taken = %q, %v; want taken, true", actual, ok)
	in.Branch = new(false)
	actual, ok = Reveal(step.Objectives[2], in)
	require.True(t, ok, "Reveal p3 not taken = %q, %v; want not taken, true", actual, ok)
	require.Equal(t, "not taken", actual, "Reveal p3 not taken = %q, %v; want not taken, true", actual, ok)
}

func TestExplainPrediction(t *testing.T) {
	c := Check{Explain: "general", WrongExplain: map[string]string{"16": "specific", "0": ""}}
	assert.Equal(t, "specific", ExplainPrediction(c, "16", false))
	assert.Equal(t, "general", ExplainPrediction(c, "17", false), "unmatched wrong answer")
	assert.Equal(t, "general", ExplainPrediction(c, "0", false), "empty explanation")
	assert.Equal(t, "general", ExplainPrediction(c, "16", true), "right answer")
	assert.Equal(t, "general", ExplainPrediction(Check{Explain: "general"}, "16", false), "no map")
}

func TestHasTestObjective(t *testing.T) {
	builds := Objective{Check: Check{Kind: "builds"}}
	tests := Objective{Check: Check{Kind: "tests_pass"}}
	assert.False(t, Step{}.HasTestObjective())
	assert.False(t, Step{Objectives: []Objective{builds}}.HasTestObjective())
	assert.True(t, Step{Objectives: []Objective{builds, tests}}.HasTestObjective())
}
