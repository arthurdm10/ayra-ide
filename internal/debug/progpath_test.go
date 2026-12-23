package debug

import (
	"strings"
	"testing"
)

func TestCheckProgramPath(t *testing.T) {
	t.Parallel()
	for _, bad := range "`|\\*?[]{}~#\n\t\x00\x1b\x7f" {
		err := CheckProgramPath("/tmp/a" + string(bad) + "b")
		if err == nil || !strings.Contains(err.Error(), "rename or move") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, ok := range []string{"/tmp/a.out", "/home/é/my prog", `/tmp/'"$();&!<> =^%,+-@:`} {
		if err := CheckProgramPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}
