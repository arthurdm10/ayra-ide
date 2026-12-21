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
		ids[c.ID] = true
		if c.Key == "" {
			continue // palette-only command
		}
		if keys[c.Key] {
			t.Errorf("duplicate key %q", c.Key)
		}
		keys[c.Key] = true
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

// keyCell renders a chord for docs/shortcuts.md, with a dash for no key.
func keyCell(key string) string {
	if key == "" {
		return "—"
	}
	return codeSpan(key)
}

func TestShortcutsDocMatchesTable(t *testing.T) {
	raw, err := os.ReadFile("../../docs/shortcuts.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	if !strings.Contains(doc, "| VS Code (default) | JetBrains | Command | ID |") {
		t.Error("docs/shortcuts.md lacks the preset table header")
	}
	for _, c := range Commands() {
		row := "| " + keyCell(KeyFor("vscode", c.ID)) + " | " + keyCell(KeyFor("jetbrains", c.ID)) + " | " + c.Title + " | `" + string(c.ID) + "` |"
		if !strings.Contains(doc, row) {
			t.Errorf("docs/shortcuts.md lacks row %q", row)
		}
	}
	if !strings.Contains(doc, "## GDB preset") {
		t.Error("docs/shortcuts.md lacks the GDB preset section")
	}
	for _, b := range GDBPanelBindings() {
		title := ""
		for _, c := range Commands() {
			if c.ID == b.ID {
				title = c.Title
			}
		}
		row := "| " + codeSpan(b.Key) + " | " + title + " | `" + string(b.ID) + "` |"
		if !strings.Contains(doc, row) {
			t.Errorf("docs/shortcuts.md lacks GDB row %q", row)
		}
	}
	rows := 0
	for line := range strings.SplitSeq(doc, "\n") {
		if strings.HasPrefix(line, "| `") || strings.HasPrefix(line, "| —") {
			rows++
		}
	}
	if want := len(Commands()) + len(GDBPanelBindings()); rows != want {
		t.Errorf("docs/shortcuts.md has %d command rows, want %d", rows, want)
	}
}
