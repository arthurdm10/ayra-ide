package toolchain

import (
	"debug/elf"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testdata/nasm-2.15.obj is a program of 9 bytes assembled with nasm 2.15.05
// -f elf64 -g -F dwarf.
func TestFixNASMDebugInfoCoversTheProgram(t *testing.T) {
	src, err := os.ReadFile("testdata/nasm-2.15.obj")
	require.NoError(t, err)
	obj := filepath.Join(t.TempDir(), "main.o")
	require.NoError(t, os.WriteFile(obj, src, 0o600))

	programRange := func() [2]uint64 {
		f, err := elf.Open(obj)
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		d, err := f.DWARF()
		require.NoError(t, err)
		unit, err := d.Reader().Next()
		require.NoError(t, err)
		ranges, err := d.Ranges(unit)
		require.NoError(t, err)
		require.Len(t, ranges, 1)
		return ranges[0]
	}
	require.Equal(t, [2]uint64{0, 0}, programRange(), "the fault to correct")

	require.NoError(t, fixNASMDebugInfo(obj))
	assert.Equal(t, [2]uint64{0, 9}, programRange())

	once, err := os.ReadFile(obj)
	require.NoError(t, err)
	require.NoError(t, fixNASMDebugInfo(obj))
	twice, err := os.ReadFile(obj)
	require.NoError(t, err)
	assert.Equal(t, once, twice, "a correct file must stay as it is")
}

func TestFixNASMDebugInfoLeavesOtherFormats(t *testing.T) {
	obj := filepath.Join(t.TempDir(), "main.o")
	require.NoError(t, os.WriteFile(obj, []byte("flat binary"), 0o600))
	require.NoError(t, fixNASMDebugInfo(obj))
	got, err := os.ReadFile(obj)
	require.NoError(t, err)
	assert.Equal(t, "flat binary", string(got))
}
