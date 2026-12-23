package tutorial

import "testing"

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
		if err != nil || got != tc.want {
			t.Errorf("ParseAnswer(%q) = %q, %v; want %q, nil", tc.in, got, err, tc.want)
		}
	}

	for _, bad := range []string{"", "abc", "1_000", "0x", "18446744073709551616", "-9223372036854775809", "1.5"} {
		if got, err := ParseAnswer(valCheck, bad); err == nil {
			t.Errorf("ParseAnswer(%q) succeeded with %q, want error", bad, got)
		}
	}

	brCheck := Check{Kind: "predict", Answer: "branch"}
	for _, ok := range []string{"taken", "not taken"} {
		got, err := ParseAnswer(brCheck, ok)
		if err != nil || got != ok {
			t.Errorf("branch ParseAnswer(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "yes", "Taken", "maybe"} {
		if got, err := ParseAnswer(brCheck, bad); err == nil {
			t.Errorf("branch ParseAnswer(%q) succeeded with %q, want error", bad, got)
		}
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
	if o, ok := Ask(step, in, nil); !ok || o.ID != "p1" {
		t.Fatalf("Ask at @m = %v, %v; want p1", o.ID, ok)
	}
	if _, ok := Reveal(step.Objectives[0], in); ok {
		t.Fatalf("Reveal p1 at @m succeeded, want false")
	}

	// Reveal p1 at @add.
	in.StopLine = 3
	in.Values = map[string]uint64{"$rax": 47}
	if actual, ok := Reveal(step.Objectives[0], in); !ok || actual != "47" {
		t.Fatalf("Reveal p1 at @add = %q, %v; want 47, true", actual, ok)
	}
	// Missing value -> false.
	in.Values = nil
	if _, ok := Reveal(step.Objectives[0], in); ok {
		t.Fatalf("Reveal p1 without value succeeded, want false")
	}
	// No reveal_at answers at any stop with value.
	in.StopLine = 2
	in.Values = map[string]uint64{"$rax": 5}
	if actual, ok := Reveal(step.Objectives[1], in); !ok || actual != "5" {
		t.Fatalf("Reveal p2 without reveal_at = %q, %v; want 5, true", actual, ok)
	}
	// Branch reveal.
	if _, ok := Reveal(step.Objectives[2], in); ok {
		t.Fatalf("Reveal p3 with nil Branch succeeded, want false")
	}
	in.Branch = new(true)
	if actual, ok := Reveal(step.Objectives[2], in); !ok || actual != "taken" {
		t.Fatalf("Reveal p3 taken = %q, %v; want taken, true", actual, ok)
	}
	in.Branch = new(false)
	if actual, ok := Reveal(step.Objectives[2], in); !ok || actual != "not taken" {
		t.Fatalf("Reveal p3 not taken = %q, %v; want not taken, true", actual, ok)
	}
}
