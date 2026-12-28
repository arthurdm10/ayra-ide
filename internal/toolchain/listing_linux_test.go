package toolchain_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// The files share line numbers and texts with each other, so only the include
// structure tells their rows apart. once is included twice.
func TestListingOfIncludedFiles(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 300)
	gas := map[string]string{
		"main.s":   ".include \"mac.inc\"\n.globl _start\n_start:\n nop\n.include \"a.inc\"\n ret\n.if 0\n.include \"once.inc\"\n.endif\n.include \"once.inc\"\n std\n",
		"mac.inc":  ".macro two\n nop\n nop\n.endm\n",
		"a.inc":    " cld\n.include \"once.inc\"\n two\n nop # " + long + "\n mov $1, %eax\n ret\n ret\n",
		"once.inc": " std\n ret\n",
	}
	nasm := map[string]string{
		"main.s":   "%include \"mac.inc\"\nglobal _start\n_start:\n nop\n%include \"a.inc\"\n ret\n%if 0\n%include \"once.inc\"\n%endif\n%include \"once.inc\"\n std\n",
		"mac.inc":  "%macro two 0\n nop\n nop\n%endmacro\n",
		"a.inc":    " cld\n%include \"once.inc\"\n two\n nop ; " + long + "\n mov eax, 1\n ret\n ret\n",
		"once.inc": " std\n ret\n",
	}
	want := map[string]map[int][]byte{
		"main.s":   {4: {0x90}, 6: {0xC3}, 11: {0xFD}},
		"a.inc":    {1: {0xFC}, 3: {0x90, 0x90}, 4: {0x90}, 5: {0xB8, 1, 0, 0, 0}, 6: {0xC3}, 7: {0xC3}},
		"once.inc": {1: {0xFD}, 2: {0xC3}},
	}
	for _, tt := range []struct {
		backend toolchain.Backend
		files   map[string]string
	}{{toolchain.GASBackend{}, gas}, {toolchain.NASMBackend{}, nasm}} {
		kind := tt.backend.Kind()
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			if !tt.backend.Available() {
				t.Skipf("%s is not installed", kind)
			}
			root := t.TempDir()
			var included []lang.IncludedSource
			for name, text := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
				if name != "main.s" {
					included = append(included, lang.IncludedSource{DocID: name, Target: name, Text: text})
				}
			}
			br, err := tt.backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: filepath.Join(root, "main.s"), WorkDir: root})
			require.NoError(t, err)
			t.Cleanup(func() { _ = br.Cleanup() })
			lst, err := os.ReadFile(br.ListingPath)
			require.NoError(t, err)
			assert.Equal(t, want, toolchain.ParseListing(kind, string(lst), "main.s", tt.files["main.s"], included), "%s", lst)
		})
	}

	// nasm 2.15 numbers included rows on from the %include line.
	lst, err := os.ReadFile("testdata/listing/nasm-2.15.lst")
	require.NoError(t, err)
	src, err := os.ReadFile("testdata/listing/nasm.asm")
	require.NoError(t, err)
	inc := lang.IncludedSource{DocID: "inc.inc", Target: "inc.inc", Text: "inc_nop:\n    nop\n    mov eax, 7\n"}
	got := toolchain.ParseListing(toolchain.KindNASM, string(lst), "nasm.asm", string(src), []lang.IncludedSource{inc})
	assert.NotContains(t, got, "inc.inc")
	assert.Contains(t, got, "nasm.asm")
}
