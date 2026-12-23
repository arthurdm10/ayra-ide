//go:build linux

package debug

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// atEntry is the AT_ENTRY auxiliary vector tag.
const atEntry = 9

// readAuxvEntry returns AT_ENTRY of pid: the program's entry address as
// relocated by the kernel, known from the first stop with or without symbols.
// It fails for an unknown pid, an unreadable vector or a 32-bit process.
func readAuxvEntry(pid int) (uint64, error) {
	if pid <= 0 {
		return 0, errors.New("unknown process id")
	}
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/auxv", pid))
	if err != nil {
		return 0, err
	}
	entry, ok := parseAuxvEntry(raw)
	if !ok {
		return 0, fmt.Errorf("no AT_ENTRY in the auxiliary vector of process %d", pid)
	}
	return entry, nil
}

// parseAuxvEntry finds AT_ENTRY in the 64-bit tag and value pairs of an
// auxiliary vector, stopping at AT_NULL.
func parseAuxvEntry(raw []byte) (uint64, bool) {
	for ; len(raw) >= 16; raw = raw[16:] {
		switch binary.LittleEndian.Uint64(raw) {
		case 0:
			return 0, false
		case atEntry:
			return binary.LittleEndian.Uint64(raw[8:]), true
		}
	}
	return 0, false
}
