package debug

import (
	"strings"
	"testing"
)

func TestExplainFlagChanges(t *testing.T) {
	flags := []FlagEntry{
		{Name: "CF", Set: false, Changed: true},
		{Name: "ZF", Set: true, Changed: true},
		{Name: "OF", Set: false, Changed: true},
		{Name: "SF", Set: false, Changed: false},
	}

	reasons := ExplainFlagChanges("xor eax, eax", flags)
	if len(reasons) != 3 {
		t.Fatalf("got %d reasons, want 3 changed flags", len(reasons))
	}
	byFlag := make(map[string]FlagReason, len(reasons))
	for _, r := range reasons {
		byFlag[r.Flag] = r
	}
	if !strings.Contains(strings.ToLower(byFlag["ZF"].Reason), "zero") {
		t.Errorf("ZF reason = %q, want mention of zero", byFlag["ZF"].Reason)
	}
	if !strings.Contains(strings.ToLower(byFlag["CF"].Reason), "cleared") {
		t.Errorf("CF reason = %q, want mention of cleared", byFlag["CF"].Reason)
	}

	cmpReasons := ExplainFlagChanges("cmp rax, rbx", []FlagEntry{{Name: "ZF", Set: true, Changed: true}})
	if len(cmpReasons) != 1 || !strings.Contains(strings.ToLower(cmpReasons[0].Reason), "equal") {
		t.Errorf("cmp ZF reason = %+v, want mention of equal", cmpReasons)
	}

	if got := ExplainFlagChanges("", flags); len(got) != 0 {
		t.Errorf("empty insn returned %+v, want nil", got)
	}
}

func TestExplainFlagChangesCmpCarrySyntaxNeutral(t *testing.T) {
	for _, tc := range []struct {
		insn string
		set  bool
		want string
	}{
		{"cmp rax, rbx", true, "destination < source"},
		{"cmpq %rbx, %rax", true, "destination < source"},
		{"cmp rax, rbx", false, "destination >= source"},
		{"cmpq %rbx, %rax", false, "destination >= source"},
	} {
		got := ExplainFlagChanges(tc.insn, []FlagEntry{{Name: "CF", Set: tc.set, Changed: true}})
		if len(got) != 1 || !strings.Contains(got[0].Reason, tc.want) {
			t.Errorf("ExplainFlagChanges(%q, set=%v) = %+v, want %q", tc.insn, tc.set, got, tc.want)
		}
	}
}

// GDB pads the mnemonic with spaces or tabs and may prefix it (lock, rep).
func TestExplainFlagChangesMnemonicParsing(t *testing.T) {
	zf := []FlagEntry{{Name: "ZF", Set: true, Changed: true}}
	for _, insn := range []string{"cmp    rax,rbx", "cmp\trax,rbx", "lock cmp rax,rbx", "  CMP rax, rbx"} {
		got := ExplainFlagChanges(insn, zf)
		if len(got) != 1 || !strings.Contains(got[0].Reason, "equal") {
			t.Errorf("ExplainFlagChanges(%q) = %+v, want the cmp explanation", insn, got)
		}
	}
}
