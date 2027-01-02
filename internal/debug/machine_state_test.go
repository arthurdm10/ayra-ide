package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Output of QEMU's `info registers` while a boot sector goes from 16 to 64-bit
// code, without the lines nothing reads.
const (
	infoReal = `EAX=0000aa55 EBX=00000000 ECX=00000000 EDX=00000080
EIP=00007c00 EFL=00000202 [-------] CPL=0 II=0 A20=1 SMM=0 HLT=0
ES =0000 00000000 0000ffff 00009300
CS =07c0 00007c00 0000ffff 00009b00
SS =9000 00090000 0000ffff 00009300
DS =0000 00000000 0000ffff 00009300
FS =0000 00000000 0000ffff 00009300
GS =0000 00000000 0000ffff 00009300
LDT=0000 00000000 0000ffff 00008200
TR =0000 00000000 0000ffff 00008b00
GDT=     00000000 00000000
IDT=     00000000 000003ff
CR0=00000010 CR2=00000000 CR3=00000000 CR4=00000000
EFER=0000000000000000
`
	infoProtected16 = `CS =0000 00000000 0000ffff 00009b00 DPL=0 CS16 [-RA]
SS =0000 00000000 0000ffff 00009300 DPL=0 DS16 [-WA]
GDT=     00007c98 0000001f
IDT=     00000000 000003ff
CR0=00000011 CR2=00000000 CR3=00000000 CR4=00000000
EFER=0000000000000000
`
	info32 = `CS =0008 00000000 ffffffff 00cf9a00 DPL=0 CS32 [-R-]
SS =0010 00000000 ffffffff 00cf9300 DPL=0 DS   [-WA]
GDT=     0000000000007c98 0000001f
IDT=     0000000000000000 000003ff
CR0=80000011 CR2=0000000000000000 CR3=0000000000001000 CR4=00000020
EFER=0000000000000500
`
	info64 = `RIP=0000000000007c88 RFL=00000086 [--S--P-] CPL=0 II=0 A20=1 SMM=0 HLT=0
CS =0018 0000000000000000 ffffffff 00af9a00 DPL=0 CS64 [-R-]
SS =0010 0000000000000000 ffffffff 00cf9300 DPL=0 DS   [-WA]
GDT=     0000000000007c98 0000001f
IDT=     0000000000000000 000003ff
CR0=80000011 CR2=0000000000000000 CR3=0000000000001000 CR4=00000020
EFER=0000000000000500
`
	// A 32-bit segment may set the L flag, which means nothing outside long mode.
	infoLWithoutLMA = `CS =0008 00000000 ffffffff 00ef9a00 DPL=0 CS32 [-R-]
SS =0010 00000000 ffffffff 00cf9300 DPL=0 DS   [-WA]
GDT=     00007c98 0000001f
IDT=     00000000 000003ff
CR0=00000011 CR2=00000000 CR3=00000000 CR4=00000000
EFER=0000000000000000
`
)

func TestParseInfoRegisters(t *testing.T) {
	for name, tt := range map[string]struct {
		text      string
		bits      int
		protected bool
		mode      string
	}{
		"real":                  {infoReal, 16, false, "16-bit real"},
		"before the far jump":   {infoProtected16, 16, true, "16-bit protected"},
		"32-bit":                {info32, 32, true, "32-bit protected"},
		"64-bit":                {info64, 64, true, "64-bit long"},
		"L flag, no long mode":  {infoLWithoutLMA, 32, true, "32-bit protected"},
		"Windows-style newline": {"\r\n" + info64, 64, true, "64-bit long"},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, err := parseInfoRegisters(tt.text)
			require.NoError(t, err)
			assert.Equal(t, tt.bits, m.Bits)
			assert.Equal(t, tt.protected, m.Protected)
			assert.Equal(t, tt.mode, m.Mode())
		})
	}

	m, control, err := parseInfoRegisters(infoReal)
	require.NoError(t, err)
	assert.Equal(t, []Segment{
		{"CS", 0x07c0, 0x7c00, 0xffff, 0x9b00}, {"SS", 0x9000, 0x90000, 0xffff, 0x9300}, {"DS", 0, 0, 0xffff, 0x9300},
		{"ES", 0, 0, 0xffff, 0x9300}, {"FS", 0, 0, 0xffff, 0x9300}, {"GS", 0, 0, 0xffff, 0x9300},
	}, m.Segments)
	assert.Equal(t, Segment{Name: "IDT", Limit: 0x3ff}, m.IDT)
	assert.Equal(t, uint64(0x7c14), m.codeAddr(0x14))
	assert.Equal(t, uint64(0x90ffe), m.stackAddr(0x10ffe), "only SP counts in a 16-bit stack")
	assert.Equal(t, uint64(0x10), control["cr0"])

	m, control, err = parseInfoRegisters(info64)
	require.NoError(t, err)
	assert.Equal(t, uint64(0xffff800000001000), m.codeAddr(0xffff800000001000))
	assert.Equal(t, uint64(0xffff800000001000), m.stackAddr(0xffff800000001000))
	assert.Equal(t, map[string]uint64{"cr0": 0x80000011, "cr2": 0, "cr3": 0x1000, "cr4": 0x20, "efer": 0x500}, control)

	for _, text := range []string{"", "unknown command: 'info registers'", "CS =0018 xyz"} {
		_, _, err := parseInfoRegisters(text)
		require.Error(t, err, "%q", text)
	}
}

func TestDecodeMachineControl(t *testing.T) {
	regs := decodeMachineControl(map[string]uint64{"cr0": 0x80000011, "cr3": 0x1000, "cr4": 0x20, "efer": 0x500},
		map[string]uint64{"cr0": 0x11, "cr3": 0x1000, "cr4": 0x20}, true)
	require.Len(t, regs, 5)
	assert.Equal(t, "CR0", regs[0].Name)
	assert.Equal(t, "PE ET PG", regs[0].Summary())
	assert.True(t, regs[0].Changed)
	assert.False(t, regs[2].Changed)
	assert.Equal(t, "PAE", regs[3].Summary())
	assert.Equal(t, "LME LMA", regs[4].Summary())
}

func TestParseScreen(t *testing.T) {
	cells := parseMonitorWords("000b8000: 0x07650753 0x07420761 \r\n000b8010: 0x074f0749\r\n")
	assert.Equal(t, []uint16{0x0753, 0x0765, 0x0761, 0x0742, 0x0749, 0x074f}, cells)
	assert.Empty(t, parseMonitorWords("000b8000: Cannot access memory\n"))
}
