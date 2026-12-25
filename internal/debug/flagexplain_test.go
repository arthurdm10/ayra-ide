package debug

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExplainFlagChanges(t *testing.T) {
	flags := []FlagEntry{
		{Name: "CF", Set: false, Changed: true},
		{Name: "ZF", Set: true, Changed: true},
		{Name: "OF", Set: false, Changed: true},
		{Name: "SF", Set: false, Changed: false},
	}

	reasons := ExplainFlagChanges("xor eax, eax", flags)
	require.Len(t, reasons, 3, "got %d reasons, want 3 changed flags", len(reasons))
	byFlag := make(map[string]FlagReason, len(reasons))
	for _, r := range reasons {
		byFlag[r.Flag] = r
	}
	assert.Contains(t, strings.ToLower(byFlag["ZF"].Reason), "zero", "ZF reason = %q, want mention of zero", byFlag["ZF"].Reason)
	assert.Contains(t, strings.ToLower(byFlag["CF"].Reason), "cleared", "CF reason = %q, want mention of cleared", byFlag["CF"].Reason)

	cmpReasons := ExplainFlagChanges("cmp rax, rbx", []FlagEntry{{Name: "ZF", Set: true, Changed: true}})
	if assert.Len(t, cmpReasons, 1, "cmp ZF reason") {
		assert.Contains(t, strings.ToLower(cmpReasons[0].Reason), "equal", "cmp ZF reason")
	}

	assert.Empty(t, ExplainFlagChanges("", flags), "empty insn")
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
		if assert.Len(t, got, 1, "ExplainFlagChanges(%q, set=%v)", tc.insn, tc.set) {
			assert.Contains(t, got[0].Reason, tc.want, "ExplainFlagChanges(%q, set=%v)", tc.insn, tc.set)
		}
	}
}

// GDB pads the mnemonic with spaces or tabs and may prefix it (lock, rep).
func TestExplainFlagChangesMnemonicParsing(t *testing.T) {
	zf := []FlagEntry{{Name: "ZF", Set: true, Changed: true}}
	for _, insn := range []string{"cmp    rax,rbx", "cmp\trax,rbx", "lock cmp rax,rbx", "  CMP rax, rbx"} {
		got := ExplainFlagChanges(insn, zf)
		if assert.Len(t, got, 1, "ExplainFlagChanges(%q)", insn) {
			assert.Contains(t, got[0].Reason, "equal", "ExplainFlagChanges(%q)", insn)
		}
	}
}
