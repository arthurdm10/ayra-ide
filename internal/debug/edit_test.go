package debug

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateWritableRegister(t *testing.T) {
	accepted := []struct {
		in   string
		want string
	}{
		{"rax", "rax"},
		{"$rax", "rax"},
		{"RAX", "rax"},
		{"$R15", "r15"},
		{"eflags", "eflags"},
		{"$EFLAGS", "eflags"},
		{" rdi ", "rdi"},
		{"rsp", "rsp"},
		{"rbp", "rbp"},
		{"r8", "r8"},
	}
	for _, tc := range accepted {
		got, err := validateWritableRegister(tc.in)
		if !assert.NoError(t, err, "validateWritableRegister(%q)", tc.in) {
			continue
		}
		assert.Equal(t, tc.want, got, "validateWritableRegister(%q)", tc.in)
	}

	rejected := []string{
		"",
		"   ",
		"rip",
		"$rip",
		"pc",
		"$pc",
		"cs",
		"xmm0",
		"rax;quit",
		"rax\nquit",
		"rax\x00",
	}
	for _, in := range rejected {
		got, err := validateWritableRegister(in)
		assert.Error(t, err, "validateWritableRegister(%q) = %q, want error", in, got)
	}
}

func TestFlagBitByName(t *testing.T) {
	want := map[string]uint{
		"CF": 0,
		"PF": 2,
		"AF": 4,
		"ZF": 6,
		"SF": 7,
		"DF": 10,
		"OF": 11,
	}
	for name, wantBit := range want {
		bit, err := flagBitByName(name)
		assert.NoError(t, err, "flagBitByName(%q)", name)
		assert.Equal(t, wantBit, bit, "flagBitByName(%q)", name)
		bit, err = flagBitByName(strings.ToLower(name))
		assert.NoError(t, err, "flagBitByName(%q)", strings.ToLower(name))
		assert.Equal(t, wantBit, bit, "flagBitByName(%q)", strings.ToLower(name))
	}
	for _, bad := range []string{"", "IF", "TF", "RF", "ZF\n"} {
		_, err := flagBitByName(bad)
		assert.Error(t, err, "flagBitByName(%q) succeeded, want error", bad)
	}
}

func TestFormatWriteMemoryBytes(t *testing.T) {
	got, err := formatWriteMemoryBytes(0x402000, []byte{0xde, 0xad, 0x01})
	require.NoError(t, err, "formatWriteMemoryBytes unexpected error")
	const want = `-data-write-memory-bytes 0x402000 "dead01"`
	assert.Equal(t, want, got, "formatWriteMemoryBytes")

	_, err = formatWriteMemoryBytes(0x402000, nil)
	assert.Error(t, err, "expected error for empty byte slice")
	_, err = formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0xaa}, 65))
	assert.Error(t, err, "expected error for 65-byte slice")
	_, err = formatWriteMemoryBytes(0x402000, slices.Repeat([]byte{0x55}, 64))
	assert.NoError(t, err, "unexpected error for 64-byte slice")
}

// GDB runs the resume between two commands of the refresh that follows the edit.
func TestContinueDuringEditKeepsRunning(t *testing.T) {
	c, srv := newTestMIConn(t)
	s := &gdbSession{
		conn:           c,
		events:         make(chan Event, eventBuffer),
		dead:           make(chan struct{}),
		prevRegs:       map[string]uint64{},
		knownInsns:     map[uint64]DisasmLine{},
		addrBPNums:     map[uint64]string{},
		lastStop:       `*stopped,reason="end-stepping-range"`,
		pendingAddrBPs: []uint64{0x401000},
	}
	c.setOnRecord(s.handleRecord)
	eng := &GDBEngine{sess: s}
	resumed := make(chan error, 1)
	go func() {
		for {
			cmd := srv.readCmd(t)
			if cmd == "" {
				return
			}
			tok, _, _ := strings.Cut(cmd, "-")
			switch {
			case strings.Contains(cmd, "-exec-continue"):
				srv.send(t, tok+"^running")
			case strings.Contains(cmd, "-data-disassemble") && strings.Contains(cmd, "0x401000"):
				go func() { resumed <- eng.Continue() }()
				time.Sleep(50 * time.Millisecond)
				srv.send(t, tok+`^error,msg="No function contains specified address."`)
			default:
				srv.send(t, tok+"^done")
			}
		}
	}()
	require.NoError(t, eng.WriteRegister("rax", 1))
	require.NoError(t, <-resumed)
	require.True(t, s.running.Load(), "the refresh ended after the program resumed")
}
