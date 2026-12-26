package app

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommandsUnique(t *testing.T) {
	ids := map[CommandID]bool{}
	keys := map[string]bool{}
	for _, c := range Commands() {
		assert.False(t, ids[c.ID], "duplicate command ID %q", c.ID)
		ids[c.ID] = true
		if c.Key == "" {
			continue // palette-only command
		}
		assert.False(t, keys[c.Key], "duplicate key %q", c.Key)
		keys[c.Key] = true
	}
}

func TestCommandsReturnsCopy(t *testing.T) {
	cmds := Commands()
	cmds[0].Key = "changed"
	require.NotEqual(t, "changed", Commands()[0].Key, "Commands exposed the internal table")
}

// codeSpan renders s as a Markdown code span; text containing a backtick
// needs a double-backtick fence padded with spaces.
func codeSpan(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

// keyCell renders a chord for docs/shortcuts.md, with a dash for no key.
func keyCell(key string) string {
	if key == "" {
		return "—"
	}
	return codeSpan(key)
}

func TestShortcutsDocMatchesTable(t *testing.T) {
	raw, err := os.ReadFile("../../docs/shortcuts.md")
	require.NoError(t, err)
	doc := string(raw)
	assert.Contains(t, doc, "| VS Code (default) | JetBrains | Command | ID |", "docs/shortcuts.md lacks the preset table header")
	for _, c := range Commands() {
		row := "| " + keyCell(PresetKey("vscode", c.ID)) + " | " + keyCell(PresetKey("jetbrains", c.ID)) + " | " + c.Title + " | `" + string(c.ID) + "` |"
		assert.Contains(t, doc, row, "docs/shortcuts.md lacks row")
	}
	assert.Contains(t, doc, "## GDB preset", "docs/shortcuts.md lacks the GDB preset section")
	for _, b := range GDBPanelBindings() {
		title := ""
		for _, c := range Commands() {
			if c.ID == b.ID {
				title = c.Title
			}
		}
		row := "| " + codeSpan(b.Key) + " | " + title + " | `" + string(b.ID) + "` |"
		assert.Contains(t, doc, row, "docs/shortcuts.md lacks GDB row")
	}
	rows := 0
	for line := range strings.SplitSeq(doc, "\n") {
		if strings.HasPrefix(line, "| `") || strings.HasPrefix(line, "| —") {
			rows++
		}
	}
	want := len(Commands()) + len(GDBPanelBindings())
	assert.Equal(t, want, rows, "docs/shortcuts.md has %d command rows, want %d", rows, want)
}
