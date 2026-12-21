package app

import (
	"os"
	"strings"
	"testing"
)

func TestCommandsUnique(t *testing.T) {
	ids := map[CommandID]bool{}
	keys := map[string]bool{}
	for _, c := range Commands() {
		if ids[c.ID] {
			t.Errorf("duplicate command ID %q", c.ID)
		}
		if keys[c.Key] {
			t.Errorf("duplicate key %q", c.Key)
		}
		ids[c.ID], keys[c.Key] = true, true
	}
}

func TestCommandsReturnsCopy(t *testing.T) {
	cmds := Commands()
	cmds[0].Key = "changed"
	if Commands()[0].Key == "changed" {
		t.Fatal("Commands exposed the internal table")
	}
}

// codeSpan renders s as a Markdown code span; text containing a backtick
// needs a double-backtick fence padded with spaces.
func codeSpan(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

func TestShortcutsDocMatchesTable(t *testing.T) {
	raw, err := os.ReadFile("../../docs/shortcuts.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, c := range Commands() {
		row := "| " + codeSpan(c.Key) + " | " + c.Title + " | `" + string(c.ID) + "` |"
		if !strings.Contains(doc, row) {
			t.Errorf("docs/shortcuts.md lacks row %q", row)
		}
	}
	rows := 0
	for line := range strings.SplitSeq(doc, "\n") {
		if strings.HasPrefix(line, "| `") {
			rows++
		}
	}
	if rows != len(Commands()) {
		t.Errorf("docs/shortcuts.md has %d command rows, want %d", rows, len(Commands()))
	}
}
