package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/debug"
)

// With a segment base, the address is not the value of the register.
func TestMemoryExprUsesLinearAddresses(t *testing.T) {
	snap := debug.Snapshot{RIP: 0x7c14, RSP: 0x90fe, Registers: []debug.RegisterEntry{{Name: "RIP", Value: 0x14}, {Name: "RSP", Value: 0xfe}}}
	for expr, want := range map[string]uint64{"$rip": 0x7c14, "rsp+2": 0x9100} {
		got, _, err := ResolveAddressExpr(expr, snap)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}
