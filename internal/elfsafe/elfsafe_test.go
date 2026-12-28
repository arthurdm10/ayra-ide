package elfsafe

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The check reads raw headers, so it needs both classes and byte orders.
func TestCheckNamesCompressed(t *testing.T) {
	for _, class := range []elf.Class{elf.ELFCLASS32, elf.ELFCLASS64} {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			// The ELF header, then section 0 and section 1, the name table.
			ehsize, shsize, shoffAt, entAt, linkAt := 52, 40, 0x20, 0x2e, 0x18
			if class == elf.ELFCLASS64 {
				ehsize, shsize, shoffAt, entAt, linkAt = 64, 64, 0x28, 0x3a, 0x28
			}
			file := func(shstrndx uint16, flags elf.SectionFlag) []byte {
				b := make([]byte, ehsize+2*shsize)
				copy(b, elf.ELFMAG)
				b[elf.EI_CLASS], b[elf.EI_DATA] = byte(class), byte(elf.ELFDATA2LSB)
				if order == binary.BigEndian {
					b[elf.EI_DATA] = byte(elf.ELFDATA2MSB)
				}
				names := b[ehsize+shsize:]
				if class == elf.ELFCLASS64 {
					order.PutUint64(b[shoffAt:], uint64(ehsize))
					order.PutUint64(names[8:], uint64(flags))
				} else {
					order.PutUint32(b[shoffAt:], uint32(ehsize))
					order.PutUint32(names[8:], uint32(flags))
				}
				order.PutUint16(b[entAt:], uint16(shsize))
				order.PutUint16(b[entAt+4:], shstrndx)
				order.PutUint32(b[ehsize+linkAt:], 1) // for SHN_XINDEX
				return b
			}
			for name, tt := range map[string]struct {
				b    []byte
				want bool
			}{
				"compressed": {file(1, elf.SHF_COMPRESSED), true},
				"extended":   {file(uint16(elf.SHN_XINDEX), elf.SHF_COMPRESSED), true},
				"plain":      {file(1, elf.SHF_ALLOC), false},
				"undefined":  {file(0, elf.SHF_COMPRESSED), false},
				"outside":    {file(9, elf.SHF_COMPRESSED), false},
				"cut":        {file(1, elf.SHF_COMPRESSED)[:ehsize+shsize], false},
				"header":     {file(1, elf.SHF_COMPRESSED)[:20], false},
			} {
				assert.Equal(t, tt.want, errors.Is(CheckNames(bytes.NewReader(tt.b)), ErrCompressedNames), "%v %v %s", class, order, name)
			}
		}
	}
}

// A sparse file is small on disk yet holds a name table of any size.
func TestOpenSparseNameTable(t *testing.T) {
	const size = 1 << 30
	h := elf.Header64{Version: uint32(elf.EV_CURRENT), Shoff: 64, Ehsize: 64, Shentsize: 64, Shnum: 2, Shstrndx: 1}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	var b bytes.Buffer
	require.NoError(t, binary.Write(&b, binary.LittleEndian, h))
	require.NoError(t, binary.Write(&b, binary.LittleEndian, []elf.Section64{{}, {Type: uint32(elf.SHT_STRTAB), Off: 192, Size: size}}))
	path := filepath.Join(t.TempDir(), "sparse")
	require.NoError(t, os.WriteFile(path, b.Bytes(), 0o600))
	require.NoError(t, os.Truncate(path, 192+size))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f, err := Open(path)
	runtime.ReadMemStats(&after)
	assert.Nil(t, f)
	assert.ErrorIs(t, err, ErrLongNames)
	got := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, got, uint64(8), "allocated %d MiB", got)
}
