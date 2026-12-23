//go:build linux

package debug

import (
	"encoding/binary"
	"os"
	"testing"
)

func TestParseAuxvEntry(t *testing.T) {
	auxv := func(words ...uint64) []byte {
		var b []byte
		for _, w := range words {
			b = binary.LittleEndian.AppendUint64(b, w)
		}
		return b
	}
	tests := []struct {
		name string
		raw  []byte
		want uint64
		ok   bool
	}{
		{"found", auxv(6, 4096, atEntry, 0x401000, 0, 0), 0x401000, true},
		{"missing", auxv(6, 4096, 0, 0), 0, false},
		{"after AT_NULL", auxv(0, 0, atEntry, 0x401000), 0, false},
		{"odd length", append(auxv(6, 4096), 9, 0, 0), 0, false},
		{"empty", nil, 0, false},
	}
	for _, tc := range tests {
		if got, ok := parseAuxvEntry(tc.raw); got != tc.want || ok != tc.ok {
			t.Errorf("%s: parseAuxvEntry = 0x%x, %v; want 0x%x, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestReadAuxvEntry(t *testing.T) {
	if got, err := readAuxvEntry(os.Getpid()); err != nil || got == 0 {
		t.Errorf("readAuxvEntry(self) = 0x%x, %v; want a non-zero entry", got, err)
	}
	if _, err := readAuxvEntry(0); err == nil {
		t.Error("readAuxvEntry(0) = nil error, want one")
	}
}
