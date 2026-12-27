package lang

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Sources in Latin-1 and other old encodings are not valid UTF-8. An edit must
// not touch the bytes around it, since they can be the data of the program.
func TestEditsKeepBytesThatAreNotUTF8(t *testing.T) {
	t.Parallel()
	t.Run("rename symbol", func(t *testing.T) {
		t.Parallel()
		src := "# caf\xe9 é\nmsg: .ascii \"\xe9\"\n lea msg(%rip), %rax # \xff\n"
		idx := BuildWorkspaceIndex(map[string]string{"a.s": src}, nil, "gas")
		_, edits, count, err := idx.RenameEdits("a.s", len([]rune("# caf\xe9 é\nm")), "text")
		require.NoError(t, err)
		assert.Equal(t, 2, count)
		assert.Equal(t, "# caf\xe9 é\ntext: .ascii \"\xe9\"\n lea text(%rip), %rax # \xff\n", edits["a.s"])
	})
	t.Run("format", func(t *testing.T) {
		t.Parallel()
		got := FormatSource("msg:   .ascii   \"\xe9\" # caf\xe9\n", FormatOptions{TabWidth: 4, SoftTabs: true, Assembler: "gas", DocID: "a.s"})
		assert.Contains(t, got, "\"\xe9\"")
		assert.Contains(t, got, "caf\xe9")
	})
}
