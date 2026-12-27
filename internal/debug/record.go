package debug

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// defaultRecordMaxInsns matches GDB's built-in `record full insn-number-max`.
const defaultRecordMaxInsns = 200000

// vexRecorded holds the VEX opcodes GDB can record, by the release that added
// them. They are the case labels of i386_record_vex in GDB's i386-tdep.c; no
// VEX instruction is recorded before GDB 16. An opcode missing here only ends a
// recording early, but one listed by mistake can lock the session. GDB 18 also
// accepts 0x67, which is left out because its source has no label for it.
var vexRecorded = []struct {
	major   int
	opcodes string
}{
	{16, "\x58\x59\x60\x61\x62\x68\x69\x6a\x6c\x6d\x6e\x6f\x74\x75\x76\x77\x78\x79\x7e\x7f\xd6\xd7\xeb\xef"},
	{17, "\x00\x01\x02\x04\x05\x06\x0c\x0d\x0e\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a" +
		"\x20\x21\x22\x28\x29\x2a\x2b\x2c\x2d\x2e\x2f\x36\x38\x39\x40\x46\x4a\x4b\x4c\x57" +
		"\x5a\x5b\x5c\x5d\x5e\x5f\x63\x6b\x70\x71\x72\x73\xc4\xc5\xc6\xd0\xd1\xd2\xd3\xd4\xd5\xdb\xdf" +
		"\xe1\xe2\xe4\xe5\xe6\xf1\xf2\xf3\xf4\xf6\xfc\xfd\xfe"},
	{18, "\xf0\xf5\xf7"},
}

// recordRefuses reports whether `record full` on GDB gdbMajor refuses the
// machine code insn. Resuming on such an instruction can leave the session
// unable to run again, so callers end the recording first. An unknown version
// (0) counts as one that records no VEX instruction. It covers the refusals
// decided by the opcode alone; others, such as a write to an invalid address,
// are only known once GDB reports them.
func recordRefuses(insn []byte, gdbMajor int) bool {
	insn = bytes.TrimLeft(insn, "\x26\x2e\x36\x3e\x64\x65\x67") // segment and address-size prefixes
	if len(insn) == 0 {
		return false
	}
	at := 2 // of the opcode, after a two-byte VEX prefix
	switch insn[0] {
	case 0x9e, 0x9f, 0x62: // sahf, lahf, AVX-512
		return true
	case 0xc4:
		at = 3
	case 0xc5:
	default:
		return false
	}
	if len(insn) <= at {
		return false
	}
	for _, set := range vexRecorded {
		if gdbMajor >= set.major && strings.IndexByte(set.opcodes, insn[at]) >= 0 {
			return false
		}
	}
	return true
}

// RecordMode tracks the lifecycle of GDB's `record full` execution log.
type RecordMode uint8

// Execution recording states reported in Snapshot.Record.
const (
	RecordOff      RecordMode = iota // recording is disabled
	RecordFull                       // GDB `record full` is active
	RecordReadOnly                   // cap or unsupported instruction stopped live recording; history remains browsable
	RecordReplay                     // an rr replay: a complete recording, reversible without a cap
)

// String returns a concise lowercase label for m.
func (m RecordMode) String() string {
	switch m {
	case RecordFull:
		return "full"
	case RecordReadOnly:
		return "readonly"
	case RecordReplay:
		return "replay"
	default:
		return "off"
	}
}

// RecordStatus summarizes the active execution-recording state attached to each
// stopped Snapshot so UIs can show progress, cap warnings, and history bounds.
type RecordStatus struct {
	Mode           RecordMode
	Logged         int
	Max            int
	AtHistoryStart bool
	AtHistoryEnd   bool // parked at the end of an rr recording; only reverse execution is possible
	Message        string
}

// recordInfo is the parsed form of GDB's `info record` console output.
type recordInfo struct {
	active  bool
	replay  bool // positioned inside the log, where running forward replays it
	lowest  int
	highest int
	logged  int
	max     int
}

// atCap reports whether the log has wrapped (oldest entries dropped) or is
// full. Under `confirm off` GDB wraps silently, so this is the only signal.
func (r recordInfo) atCap() bool {
	if !r.active {
		return false
	}
	return r.lowest > 1 || (r.max > 0 && r.logged >= r.max)
}

var (
	reRecLowest  = regexp.MustCompile(`Lowest recorded instruction number is (\d+)\.`)
	reRecHighest = regexp.MustCompile(`Highest recorded instruction number is (\d+)\.`)
	reRecLogged  = regexp.MustCompile(`Log contains (\d+) instructions?\.`)
	reRecMax     = regexp.MustCompile(`Max logged instructions is (\d+)\.`)
)

// parseInfoRecord extracts the counters from `info record` output. Missing
// lines leave the matching field zero.
func parseInfoRecord(text string) recordInfo {
	var info recordInfo
	if strings.Contains(text, "Active record target: record-full") {
		info.active = true
	}
	info.replay = strings.Contains(text, "Replay mode:")
	if m := reRecLowest.FindStringSubmatch(text); len(m) == 2 {
		info.lowest, _ = strconv.Atoi(m[1])
	}
	if m := reRecHighest.FindStringSubmatch(text); len(m) == 2 {
		info.highest, _ = strconv.Atoi(m[1])
	}
	if m := reRecLogged.FindStringSubmatch(text); len(m) == 2 {
		info.logged, _ = strconv.Atoi(m[1])
	}
	if m := reRecMax.FindStringSubmatch(text); len(m) == 2 {
		info.max, _ = strconv.Atoi(m[1])
	}
	return info
}

// isNoHistoryMsg matches the stream text GDB prints when reverse execution
// reaches the start of the log; GDB 12–13 emit no `reason="no-history"`.
func isNoHistoryMsg(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "no more reverse-execution history") ||
		strings.Contains(low, "reached end of recorded history") ||
		strings.Contains(low, "backward execution from here not possible")
}

// isRecordGotoMsg matches the stream text GDB prints when `record goto` moved
// to another instruction of the log, which is not reported as a stop.
func isRecordGotoMsg(s string) bool {
	return strings.HasPrefix(s, "Go forward to insn number") || strings.HasPrefix(s, "Go backward to insn number")
}

const recordFailedMsg = "failed to record execution log"

// isRecordUnsupportedMsg matches GDB's refusal to log an instruction it cannot
// decode, a system call it does not know, or a write to an invalid address.
func isRecordUnsupportedMsg(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "process record does not support") ||
		strings.Contains(low, "process record and replay target doesn't support") ||
		strings.Contains(low, recordFailedMsg)
}

// recordRefusalText returns the more useful of two refusal lines: GDB names the
// instruction first and then repeats the failure in general terms.
func recordRefusalText(prev, line string) string {
	if prev != "" && strings.Contains(line, recordFailedMsg) {
		return prev
	}
	return strings.TrimSpace(line)
}

// isRecordExitMsg matches the text GDB prints instead of running a recorded
// program's exit system call. The log stays intact, so it is not a refusal.
func isRecordExitMsg(s string) bool {
	return strings.Contains(s, "Process record: inferior program stopped")
}

// recordStopLine names the reason in the *stopped record GDB sends after it
// could not record an instruction. GDB reports signal 0 there, as at the
// program's entry. Any other record is returned unchanged.
func recordStopLine(line string) string {
	if extractField(line, "signal-name") != "0" {
		return line
	}
	return recordStopFields.Replace(line)
}

var recordStopFields = strings.NewReplacer(
	`reason="signal-received"`, `reason="record-stopped"`,
	`,signal-name="0"`, "",
	`,signal-meaning="Signal 0"`, "",
)
