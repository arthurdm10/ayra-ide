package toolchain

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// The programs in docs/bare-metal.md name their assembler and machine after the
// language of the code block.
func TestBareMetalDocPrograms(t *testing.T) {
	doc, err := os.ReadFile("../../docs/bare-metal.md")
	require.NoError(t, err)
	programs := regexp.MustCompile("(?s)```asm (gas|nasm) (\\S+)\n(.*?)```").FindAllStringSubmatch(string(doc), -1)
	require.Len(t, programs, 4)
	for _, p := range programs {
		t.Run(p[1]+" "+p[2], func(t *testing.T) {
			var b Backend = GASBackend{}
			if p[1] == "nasm" {
				b = NASMBackend{}
			}
			br, err := b.Build(t.Context(), BuildRequest{Source: p[3], Machine: p[2]})
			t.Cleanup(func() { _ = br.Cleanup() })
			require.NoError(t, err, br.BuildLog)
			if p[2] == MachineBootSector {
				require.NotEmpty(t, br.ImagePath)
			}
		})
	}
}
