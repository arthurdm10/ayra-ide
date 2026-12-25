//go:build linux

package debug

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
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
		got, ok := parseAuxvEntry(tc.raw)
		assert.Equal(t, tc.want, got, "%s", tc.name)
		assert.Equal(t, tc.ok, ok, "%s", tc.name)
	}
}

func TestReadAuxvEntry(t *testing.T) {
	got, err := readAuxvEntry(os.Getpid())
	assert.NoError(t, err)
	assert.NotZero(t, got)
	_, err = readAuxvEntry(0)
	assert.Error(t, err, "readAuxvEntry(0) = nil error, want one")
}
