package app

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

// What a register points at is program memory, which only the inspector shows:
// headless output, copied text and the prompt of Explain with AI leave it out.
func TestExplainedValuesStayOutOfOutput(t *testing.T) {
	outputs := func(s StateSnapshot) map[string]string {
		snapshot, err := json.Marshal(NewHeadlessSnapshot(s))
		require.NoError(t, err)
		return map[string]string{
			"headless JSON":  string(snapshot),
			"headless text":  FormatHeadlessText(s),
			"registers text": FormatRegistersText(s.Debug, RegFmtHex, RegFmtDec, RegFmtBin),
			"stack text":     FormatStackText(s.Debug),
			"history text":   FormatHistoryText([]StopHistoryEntry{makeHistoryEntry("prog.s", s.Debug)}),
			"AI prompt":      string(explainDebugState(s)),
		}
	}
	want := outputs(stoppedState())

	s := stoppedState()
	r := &s.Debug.Registers[0]
	r.Symbol, r.Class = "secret", "data"
	r.Chain = []debug.TelescopeHop{{Address: 0x402000, Class: "rodata", Symbol: "secret", ASCII: "secret", Cut: true}}
	s.Debug.SyscallCall = &debug.SyscallCall{Number: 1, Args: [6]uint64{1, 0x402000, 6}, Mem: [6][]byte{1: []byte("secret")}}
	assert.Equal(t, want, outputs(s))
}
