package debug

import "testing"

func TestParseInfoRecord(t *testing.T) {
	raw := `Active record target: record-full
Record mode:
Lowest recorded instruction number is 3.
Highest recorded instruction number is 7.
Log contains 5 instructions.
Max logged instructions is 6.
`
	info := parseInfoRecord(raw)
	if !info.active {
		t.Fatal("active = false, want true")
	}
	if info.lowest != 3 || info.highest != 7 || info.logged != 5 || info.max != 6 {
		t.Fatalf("got %+v, want lowest=3 highest=7 logged=5 max=6", info)
	}
	if !info.atCap() {
		t.Fatal("atCap() = false, want true when lowest > 1")
	}

	okInfo := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 4.
Log contains 4 instructions.
Max logged instructions is 200000.
`)
	if okInfo.atCap() {
		t.Fatal("atCap() = true, want false below cap")
	}

	hitMax := parseInfoRecord(`Active record target: record-full
Lowest recorded instruction number is 1.
Highest recorded instruction number is 6.
Log contains 6 instructions.
Max logged instructions is 6.
`)
	if !hitMax.atCap() {
		t.Fatal("atCap() = false, want true when logged >= max")
	}

	inactive := parseInfoRecord("No active record target.\n")
	if inactive.active || inactive.atCap() {
		t.Fatalf("unexpected inactive info: %+v", inactive)
	}
}

func TestRecordStreamMatchers(t *testing.T) {
	noHistCases := []string{
		"Reached end of recorded history; stopping.\n",
		"Backward execution from here not possible.\n",
		"No more reverse-execution history.\n",
	}
	for _, s := range noHistCases {
		if !isNoHistoryMsg(s) {
			t.Errorf("isNoHistoryMsg(%q) = false, want true", s)
		}
	}
	if isNoHistoryMsg("Following forward execution will be added to history.\n") {
		t.Error("forward replay boundary must not match isNoHistoryMsg")
	}

	unsupCases := []string{
		"Process record does not support VEX instruction 0xa8 at address 0x401007.\n",
		"Process record: failed to record execution log.",
	}
	for _, s := range unsupCases {
		if !isRecordUnsupportedMsg(s) {
			t.Errorf("isRecordUnsupportedMsg(%q) = false, want true", s)
		}
	}
	if isRecordUnsupportedMsg("Continuing.\n") {
		t.Error("ordinary text matched isRecordUnsupportedMsg")
	}
}

func TestRecordModeString(t *testing.T) {
	if got := RecordOff.String(); got != "off" {
		t.Errorf("RecordOff.String() = %q, want off", got)
	}
	if got := RecordFull.String(); got != "full" {
		t.Errorf("RecordFull.String() = %q, want full", got)
	}
	if got := RecordReadOnly.String(); got != "readonly" {
		t.Errorf("RecordReadOnly.String() = %q, want readonly", got)
	}
	if got := RecordReplay.String(); got != "replay" {
		t.Errorf("RecordReplay.String() = %q, want replay", got)
	}
}

func TestUnrecordableInsn(t *testing.T) {
	for insn, want := range map[string]bool{
		"vfmadd213ps ymm0,ymm1,ymm2":    true,
		"VFNMSUB231SD xmm0,xmm1,xmm2":   true,
		"vfmaddsub132pd ymm0,ymm1,ymm2": true,
		"vpaddq ymm1,ymm1,ymm1":         false,
		"add rax,1":                     false,
		"lock add [rax],1":              false,
		"":                              false,
	} {
		if got := unrecordableInsn(insn); got != want {
			t.Errorf("unrecordableInsn(%q) = %v, want %v", insn, got, want)
		}
	}
}

func TestIsReverseExec(t *testing.T) {
	for cmd, want := range map[string]bool{
		"reverse-continue": true, "reverse-c": true, "reverse-continue&": true, "rc 2": true,
		"reverse-stepi 3": true, "reverse-step": true, "rs": true, "rsi": true,
		"reverse-next": true, "reverse-nexti": true, "rn": true, "rni": true, "reverse-finish": true,
		"reverse-search main": false, "reverse": false, "rev main": false, "record": false,
		"rc_info": false, "rs2": false, "rc.x": false, "reverse-find": false, "reverse-cool": false, "reverse-": false,
		"help reverse-continue": false, "print rc": false, "stepi": false, "": false,
	} {
		if got := isReverseExec(cmd); got != want {
			t.Errorf("isReverseExec(%q) = %v, want %v", cmd, got, want)
		}
	}
}
