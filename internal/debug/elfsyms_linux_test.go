package debug

import (
	"debug/elf"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A binary whose symbols elfsafe refuses must still be debuggable.
func TestGDBEngineWithoutELFSymbols(t *testing.T) {
	eng, br := gdbFixture(t, "")
	ch, _ := startSession(t, eng, LaunchSpec{BinaryPath: br.BinaryPath})
	eng.sess.syms = nil // what a refused file leaves; the session is stopped

	require.NoError(t, eng.StepInstruction())
	snap := waitEvent(t, ch, EventStopped, 5*time.Second).Snapshot
	assert.NotZero(t, snap.RIP)
	assert.NotEmpty(t, snap.Registers)
	assert.NotEmpty(t, snap.Stack)
	assert.False(t, snap.LoadBiasKnown)
}

func TestSymbolsBelow(t *testing.T) {
	bin, entry := ldFixture(t, `.intel_syntax noprefix
.set limit, 4100
.global _start, zf
_start:
    nop
zf:
af:
    nop
again:
    nop
.data
value: .quad 1
`)
	es := loadELFSymbols(bin)
	require.NotNil(t, es)
	assert.Equal(t, []frameSym{{"again", entry + 2}, {"zf", entry + 1}, {"_start", entry}}, es.below(entry+2, 9),
		"one name for each address, a global one if there is one")
	assert.Equal(t, []frameSym{{"zf", entry + 1}}, es.below(entry+1, 1))
	assert.Empty(t, es.below(entry-0x1000, 9), "before the code")
	value, ok := es.lookup("value")
	require.True(t, ok)
	assert.Empty(t, es.below(value, 9), "data")
	assert.Empty(t, (*elfSymbols)(nil).below(entry, 9))
}

func TestAddressTaken(t *testing.T) {
	const src = `.intel_syntax noprefix
.global _start
_start:
    call called
    jmp jumped
    jge jumped
    lea rax, [rip+loaded]
%s
called: nop
jumped: nop
loaded: nop
stored: nop
low: nop
high: nop
odd: nop
unused: nop
.data
.balign 8
.quad stored
.quad 0x1000 # the address of _start in the PIEs
.byte 1
.quad odd
`
	for _, tc := range []struct {
		name  string
		insns string
		args  []string
		taken []string
	}{
		{"fixed address", "mov eax, offset low\nmovabs rax, offset high", nil, []string{"loaded", "stored", "low", "high", "odd"}},
		{"PIE", "mov edx, 0x1000", []string{"-pie", "--no-dynamic-linker", "-Ttext=0x1000"}, []string{"loaded", "stored", "odd"}},
		{
			// Nothing tells 0x1000 from an address there.
			"packed relocations", "", []string{"-pie", "--no-dynamic-linker", "-Ttext=0x1000", "-z", "pack-relative-relocs"},
			[]string{"_start", "loaded", "stored", "odd"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, entry := ldFixture(t, fmt.Sprintf(src, tc.insns), tc.args...)
			if slices.Contains(tc.args, "pack-relative-relocs") {
				ef, err := elf.Open(bin)
				require.NoError(t, err)
				relr := ef.Section(".relr.dyn")
				require.NoError(t, ef.Close())
				if relr == nil {
					t.Skip("this ld does not pack relocations")
				}
			}
			es := loadELFSymbols(bin)
			require.NotNil(t, es)
			es.applyBias(entry + 0x555555554000) // ignored unless PIE
			var taken []string
			for _, name := range []string{"_start", "called", "jumped", "loaded", "stored", "low", "high", "odd", "unused"} {
				addr, ok := es.lookup(name)
				require.True(t, ok, name)
				if es.addressTaken(addr) {
					taken = append(taken, name)
				}
			}
			assert.Equal(t, tc.taken, taken)
		})
	}
	assert.False(t, (*elfSymbols)(nil).addressTaken(1))
}
