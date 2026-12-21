package debug

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// parseMemoryRegion parses GDB/MI3 `-data-read-memory-bytes` output into a
// MemoryRegion of length bytes starting at base, preserving unreadable holes as
// Valid[i] == false.
func parseMemoryRegion(line string, base uint64, length int) (MemoryRegion, error) {
	reg := MemoryRegion{
		Address: base,
		Data:    make([]byte, length),
		Valid:   make([]bool, length),
	}
	body, ok := extractMIList(line, "memory")
	if !ok || strings.TrimSpace(body) == "" {
		return reg, nil
	}
	for _, tuple := range extractMITuples(body) {
		off, ok := parseHexUint64(extractField(tuple, "offset"))
		if !ok {
			off = 0
		}
		hexData := strings.TrimSpace(extractField(tuple, "contents"))
		if hexData == "" {
			continue
		}
		chunk, err := hex.DecodeString(hexData)
		if err != nil {
			return reg, fmt.Errorf("decode memory hex: %w", err)
		}
		for i, b := range chunk {
			idx := int(off) + i
			if idx >= 0 && idx < length {
				reg.Data[idx] = b
				reg.Valid[idx] = true
			}
		}
	}
	return reg, nil
}
