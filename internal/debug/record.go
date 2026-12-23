package debug

import (
	"regexp"
	"strconv"
	"strings"
)

// defaultRecordMaxInsns matches GDB's built-in `record full insn-number-max`.
const defaultRecordMaxInsns = 200000

// unrecordableInsn reports whether insn is one `record full` is known to refuse
// on every GDB release this IDE supports (the FMA family). On GDB 16–18 the
// refusal leaves the thread unable to resume, so a single step looks ahead and
// stops recording first. It is a deliberate allowlist of observed cases: other
// refused instructions, and a Continue that reaches one, still end in the
// post-failure path.
func unrecordableInsn(insn string) bool {
	m := mnemonicOf(insn)
	for _, p := range []string{"vfmadd", "vfmsub", "vfnmadd", "vfnmsub"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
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

// isRecordUnsupportedMsg matches GDB's refusal to log an instruction (VEX/FMA
// opcodes it cannot decode).
func isRecordUnsupportedMsg(s string) bool {
	low := strings.ToLower(s)
	return strings.Contains(low, "process record does not support") ||
		strings.Contains(low, "failed to record execution log")
}
