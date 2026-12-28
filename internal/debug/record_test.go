package debug

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseInfoRecord(t *testing.T) {
	raw := `Active record target: record-full
Record mode:
Lowest recorded instruction number is 3.
Highest recorded instruction number is 7.
Log contains 5 instructions.
Max logged instructions is 6.
`
	info := parseInfoRecord(raw)
	require.True(t, info.active, "active = false, want true")
	require.Equal(t, 3, info.lowest)
	require.Equal(t, 7, info.highest)
	require.Equal(t, 5, info.logged)
	require.Equal(t, 6, info.max)
	require.True(t, info.atCap(), "atCap() = false, want true when lowest > 1")

	okInfo := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 4.
Log contains 4 instructions.
Max logged instructions is 200000.
`)
	require.False(t, okInfo.atCap(), "atCap() = true, want false below cap")

	hitMax := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 6.
Log contains 6 instructions.
Max logged instructions is 6.
`)
	require.True(t, hitMax.atCap(), "atCap() = false, want true when logged >= max")

	inactive := parseInfoRecord("No active record target.\n")
	require.False(t, inactive.active, "unexpected inactive info: %+v", inactive)
	require.False(t, inactive.atCap(), "unexpected inactive info: %+v", inactive)

	require.False(t, info.replay, "Record mode")
	require.True(t, parseInfoRecord("Active record target: record-full\nReplay mode:\nLowest recorded instruction number is 1.\n").replay)
}

func TestRecordStreamMatchers(t *testing.T) {
	noHistCases := []string{
		"Reached end of recorded history; stopping.\n",
		"Backward execution from here not possible.\n",
		"No more reverse-execution history.\n",
	}
	for _, s := range noHistCases {
		assert.True(t, isNoHistoryMsg(s), "isNoHistoryMsg(%q) = false, want true", s)
	}
	assert.False(t, isNoHistoryMsg("Following forward execution will be added to history.\n"), "forward replay boundary must not match isNoHistoryMsg")

	unsupCases := []string{
		"Process record does not support VEX instruction 0xa8 at address 0x401007.\n",
		"Process record: failed to record execution log.",
		"Process record and replay target doesn't support syscall number 318\n",
	}
	for _, s := range unsupCases {
		assert.True(t, isRecordUnsupportedMsg(s), "isRecordUnsupportedMsg(%q) = false, want true", s)
	}
	assert.False(t, isRecordUnsupportedMsg("Continuing.\n"), "ordinary text matched isRecordUnsupportedMsg")

	const exit = "Process record: inferior program stopped."
	assert.False(t, isRecordUnsupportedMsg(exit), "reaching the exit syscall is not a refusal")
	assert.True(t, isRecordExitMsg(exit))
	assert.False(t, isRecordExitMsg("Process record: failed to record execution log."))
}

func TestRecordRefusalText(t *testing.T) {
	const specific = "Process record does not support instruction 0x9f at address 0x401002."
	const generic = "Process record: failed to record execution log."
	assert.Equal(t, specific, recordRefusalText("", specific+"\n"))
	assert.Equal(t, specific, recordRefusalText(specific, generic+"\n"), "the generic line replaced the reason")
	assert.Equal(t, specific, recordRefusalText(generic, specific+"\n"))
	assert.Equal(t, generic, recordRefusalText("", generic+"\n"))
}

func TestRecordRefuses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		insn   []byte
		majors []int
		want   bool
	}{
		{"lahf", []byte{0x9f}, []int{12, 18}, true},
		{"sahf", []byte{0x9e}, []int{12, 18}, true},
		{"vfmadd213ps ymm0,ymm1,ymm2", []byte{0xc4, 0xe2, 0x75, 0xa8, 0xc2}, []int{12, 16, 18, 19}, true},
		{"vaddps ymm0,ymm1,ymm2", []byte{0xc5, 0xf4, 0x58, 0xc2}, []int{0, 12, 15}, true},
		{"vaddps ymm0,ymm1,ymm2", []byte{0xc5, 0xf4, 0x58, 0xc2}, []int{16, 17, 18, 19}, false},
		{"vmovaps ymm0,ymm1", []byte{0xc5, 0xfc, 0x28, 0xc1}, []int{16}, true},
		{"vmovaps ymm0,ymm1", []byte{0xc5, 0xfc, 0x28, 0xc1}, []int{17, 18}, false},
		{"mulx eax,ebx,ecx", []byte{0xc4, 0xe2, 0x63, 0xf6, 0xc1}, []int{16}, true},
		{"mulx eax,ebx,ecx", []byte{0xc4, 0xe2, 0x63, 0xf6, 0xc1}, []int{17}, false},
		{"shlx eax,ebx,ecx", []byte{0xc4, 0xe2, 0x71, 0xf7, 0xc3}, []int{17}, true},
		{"shlx eax,ebx,ecx", []byte{0xc4, 0xe2, 0x71, 0xf7, 0xc3}, []int{18}, false},
		{"vmovaps ymm0,fs:[rax]", []byte{0x64, 0xc5, 0xfc, 0x28, 0x00}, []int{16}, true},
		{"vmovaps ymm0,fs:[rax]", []byte{0x64, 0xc5, 0xfc, 0x28, 0x00}, []int{18}, false},
		{"vaddps zmm0,zmm1,zmm2", []byte{0x62, 0xf1, 0x74, 0x48, 0x58, 0xc2}, []int{12, 18}, true},
		{"add rax,1", []byte{0x48, 0x83, 0xc0, 0x01}, []int{12, 18}, false},
		{"empty", nil, []int{18}, false},
		{"truncated c5", []byte{0xc5}, []int{12, 18}, false},
		{"truncated c4", []byte{0xc4, 0xe2, 0x75}, []int{12, 18}, false},
	} {
		for _, major := range tc.majors {
			assert.Equal(t, tc.want, recordRefuses(tc.insn, major), "%s on GDB %d", tc.name, major)
		}
	}
	for major, want := range map[int]int{16: 24, 17: 100, 18: 103} {
		recorded := 0
		for op := range 256 {
			if !recordRefuses([]byte{0xc5, 0xf4, byte(op)}, major) {
				recorded++
			}
		}
		assert.Equal(t, want, recorded, "VEX opcodes GDB %d records", major)
	}
}

func TestRecordModeString(t *testing.T) {
	got := RecordOff.String()
	assert.Equal(t, "off", got, "RecordOff.String() = %q, want off", got)
	got = RecordFull.String()
	assert.Equal(t, "full", got, "RecordFull.String() = %q, want full", got)
	got = RecordReadOnly.String()
	assert.Equal(t, "readonly", got, "RecordReadOnly.String() = %q, want readonly", got)
	got = RecordReplay.String()
	assert.Equal(t, "replay", got, "RecordReplay.String() = %q, want replay", got)
}

func TestRecordStopLine(t *testing.T) {
	const frame = `,frame={addr="0x401002",func="_start",file="t.s",fullname="/w/t.s",line="7"},thread-id="1",stopped-threads="all"`
	got := recordStopLine(`*stopped,reason="signal-received",signal-name="0",signal-meaning="Signal 0"` + frame)
	assert.Equal(t, `*stopped,reason="record-stopped"`+frame, got)
	assert.Equal(t, "record-stopped", stopReason(got))

	for _, line := range []string{
		`*stopped,reason="signal-received",signal-name="SIGSEGV",signal-meaning="Segmentation fault"` + frame,
		`*stopped,reason="end-stepping-range"` + frame,
	} {
		assert.Equal(t, line, recordStopLine(line))
	}
}

func TestHandleRecordFlags(t *testing.T) {
	var s gdbSession
	s.handleRecord(miRecord{Kind: '^', Class: "running"})
	assert.True(t, s.running.Load(), "a resume must count before its command returns, or a quick stop is lost")

	s.handleRecord(miRecord{Kind: '^', Class: "error", Line: `^error,msg="Process record: failed to record execution log."`})
	assert.True(t, s.sawRecordUnsup.Load(), "a refusal that GDB reports only as an error")
	assert.Equal(t, "Process record: failed to record execution log.", s.recordUnsupMsg)
}

func TestIsReverseExec(t *testing.T) {
	for cmd, want := range map[string]bool{
		"reverse-continue": true, "reverse-c": true, "reverse-continue&": true, "rc 2": true,
		"reverse-stepi 3": true, "reverse-step": true, "rs": true, "rsi": true,
		"reverse-next": true, "reverse-nexti": true, "rn": true, "rni": true, "reverse-finish": true,
		"reverse-search main": false, "reverse": false, "rev main": false, "record": false,
		"rc_info": false, "rs2": false, "rc.x": false, "reverse-find": false, "reverse-cool": false, "reverse-": false,
		"with print pretty on -- rc": true, "w language c -- with width 0 -- reverse-stepi 2": true,
		"with print pretty on -- stepi": false, "with rc": false, "thread apply all rc": false, "with width 0 -- taas rc": false,
		"help reverse-continue": false, "print rc": false, "stepi": false, "": false,
	} {
		assert.Equal(t, want, isReverseExec(cmd), "isReverseExec(%q)", cmd)
	}
}
