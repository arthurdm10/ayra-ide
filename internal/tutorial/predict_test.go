package tutorial

import (
	"math"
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

func TestParseFloatAnswer(t *testing.T) {
	c := Check{Kind: "predict", Answer: "float"}
	for in, want := range map[string]string{
		"0.1":                 "0.1",
		".5":                  "0.5",
		"5.":                  "5.0",
		"0.50":                "0.5",
		"1e3":                 "1000.0",
		"-2":                  "-2.0",
		"+2":                  "2.0",
		"0":                   "0.0",
		"-0.0":                "0.0", // equal to 0, so one answer
		"1e300":               "1e+300",
		"1e-9":                "1e-09",
		"inf":                 "+Inf",
		"-Inf":                "-Inf",
		"nan":                 "NaN",
		"NaN":                 "NaN",
		"0.30000000000000004": "0.30000000000000004",
	} {
		got, err := ParseAnswer(c, in)
		assert.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, bad := range []string{"", "abc", "0,1", "1,000.5", "1_000", "0x10", "0x1p-2", "1e400", "1 2"} {
		got, err := ParseAnswer(c, bad)
		assert.Error(t, err, "ParseAnswer(%q) = %q", bad, got)
	}
	got, err := ParseAnswer(c, " 0.1\t")
	require.NoError(t, err)
	assert.Equal(t, "0.1", got)
	_, err = ParseAnswer(c, "0,1")
	assert.ErrorContains(t, err, "point")
}

func TestUintAnswerIsJudgedLikeValue(t *testing.T) {
	c := Check{Kind: "predict", Answer: "uint", Expr: "$rax"}
	actual, ok := Reveal(Objective{Check: c}, Inputs{Stopped: true, Values: map[string]uint64{"$rax": math.MaxUint64}})
	require.True(t, ok)
	for _, in := range []string{"-1", "18446744073709551615", "0xffffffffffffffff"} {
		answer, err := ParseAnswer(c, in)
		require.NoError(t, err, in)
		assert.Equal(t, "18446744073709551615", answer, in)
		assert.True(t, AnswerRight(c, answer, actual), in)
	}
}

func TestFloatPrediction(t *testing.T) {
	negZero := math.Copysign(0, -1)
	sum := 0.1
	sum += 0.2 // rounded at run time, as addsd does
	for _, tc := range []struct {
		input     string
		value     float64
		tolerance float64
		actual    string
		right     bool
	}{
		{"0.1", 0.1, 0, "0.1", true},
		{"1e3", 1000, 0, "1000.0", true},
		{"0.3", sum, 0, "0.30000000000000004", false},
		{"0.3", sum, 1e-9, "0.30000000000000004", true},
		{"3.1", 3.14159, 0.01, "3.14159", false},
		{"3.14", 3.14159, 0.01, "3.14159", true},
		{"0", negZero, 0, "-0.0", true},
		{"-0", 0, 0, "0.0", true},
		{"nan", math.NaN(), 0, "NaN", true},
		{"nan", 1, 5, "1.0", false},
		{"1", math.NaN(), 5, "NaN", false},
		{"inf", math.Inf(1), 0, "+Inf", true},
		{"-inf", math.Inf(1), 5, "+Inf", false},
		{"1e300", math.Inf(1), 5, "+Inf", false},
	} {
		c := Check{Kind: "predict", Answer: "float", Expr: "$xmm0.v2_int64[0]", Tolerance: tc.tolerance}
		in := Inputs{Stopped: true, Values: map[string]uint64{c.Expr: math.Float64bits(tc.value)}}
		answer, err := ParseAnswer(c, tc.input)
		require.NoError(t, err, tc.input)
		actual, ok := Reveal(Objective{Check: c}, in)
		require.True(t, ok, tc.input)
		assert.Equal(t, tc.actual, actual)
		assert.Equal(t, tc.right, AnswerRight(c, answer, actual), "%s against %s, tolerance %g", tc.input, actual, tc.tolerance)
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
