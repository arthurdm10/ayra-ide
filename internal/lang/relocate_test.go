package lang_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestRelocateIncludes(t *testing.T) {
	t.Parallel()
	inc := func(target string) string { return ".include \"" + target + "\"\n" }
	type edits = map[string]map[string]string
	tests := []struct {
		name     string
		files    map[string]string
		dirs     []string
		old, new string
		want     edits
	}{
		{
			name:  "renamed file",
			files: map[string]string{"main.s": inc("lib.inc"), "lib.inc": ""},
			old:   "lib.inc", new: "util.inc",
			want: edits{"main.s": {"lib.inc": "util.inc"}},
		},
		{
			name:  "file moved out of the source's folder",
			files: map[string]string{"src/main.s": inc("lib.inc"), "src/lib.inc": ""},
			old:   "src/lib.inc", new: "other/lib.inc",
			want: edits{"src/main.s": {"lib.inc": "../other/lib.inc"}},
		},
		{
			name:  "still found from the root",
			files: map[string]string{"src/main.s": inc("lib.inc"), "src/lib.inc": ""},
			old:   "src/lib.inc", new: "lib.inc",
			want: edits{},
		},
		{
			name:  "main source moved away from its include",
			files: map[string]string{"src/main.s": inc("lib.inc"), "src/lib.inc": ""},
			old:   "src/main.s", new: "main.s",
			want: edits{"main.s": {"lib.inc": "src/lib.inc"}},
		},
		{
			name:  "folder moved as a whole",
			files: map[string]string{"src/main.s": inc("lib.inc"), "src/lib.inc": ""},
			old:   "src", new: "app",
			want: edits{},
		},
		{
			name:  "similar folder name is not moved",
			files: map[string]string{"main.s": inc("lib2/a.inc") + inc("lib/a.inc"), "lib/a.inc": "", "lib2/a.inc": ""},
			old:   "lib", new: "x",
			want: edits{"main.s": {"lib/a.inc": "x/a.inc"}},
		},
		{
			name: "nested include is searched from the main source",
			files: map[string]string{
				"src/main.s": inc("lib/a.inc"), "src/lib/a.inc": inc("lib/b.inc"), "src/lib/b.inc": "",
			},
			old: "src/lib", new: "src/util",
			want: edits{
				"src/main.s":     {"lib/a.inc": "util/a.inc"},
				"src/util/a.inc": {"lib/b.inc": "util/b.inc"},
			},
		},
		{
			name: "included file is not read as a main source",
			files: map[string]string{
				"main.s": inc("lib/a.inc"), "lib/a.inc": inc("x.inc"), "lib/x.inc": "", "x.inc": "",
			},
			old: "x.inc", new: "y.inc",
			want: edits{"lib/a.inc": {"x.inc": "y.inc"}},
		},
		{
			name:  "include_paths folder follows",
			files: map[string]string{"main.s": inc("a.inc"), "inc/a.inc": ""},
			dirs:  []string{"inc"},
			old:   "inc", new: "include",
			want: edits{},
		},
		{
			name:  "file renamed inside an include_paths folder",
			files: map[string]string{"main.s": inc("a.inc"), "inc/a.inc": ""},
			dirs:  []string{"inc"},
			old:   "inc/a.inc", new: "inc/b.inc",
			want: edits{"main.s": {"a.inc": "b.inc"}},
		},
		{
			name:  "a file with the same name does not take over",
			files: map[string]string{"src/main.s": inc("a.inc"), "src/a.inc": "", "a.inc": ""},
			old:   "src/a.inc", new: "lib/a.inc",
			want: edits{"src/main.s": {"a.inc": "../lib/a.inc"}},
		},
		{
			name:  "missing, absolute and commented includes stay",
			files: map[string]string{"main.s": inc("io64.s") + inc("/lib.inc") + "# " + inc("lib.inc"), "lib.inc": ""},
			old:   "lib.inc", new: "x.inc",
			want: edits{},
		},
		{
			name:  "files that include each other",
			files: map[string]string{"a.inc": inc("b.inc"), "b.inc": inc("a.inc")},
			old:   "a.inc", new: "c.inc",
			want: edits{"b.inc": {"a.inc": "c.inc"}},
		},
		{
			name:  "path that cannot be written between quotes",
			files: map[string]string{"main.s": inc("lib.inc"), "lib.inc": ""},
			old:   "lib.inc", new: `l"b.inc`,
			want: edits{"main.s": {"lib.inc": ""}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			moved := func(p string) string {
				if p == tt.old || strings.HasPrefix(p, tt.old+"/") {
					return tt.new + strings.TrimPrefix(p, tt.old)
				}
				return p
			}
			before := func(p string) bool { _, ok := tt.files[p]; return ok }
			after := func(p string) bool {
				return slices.ContainsFunc(slices.Collect(maps.Keys(tt.files)), func(f string) bool { return moved(f) == p })
			}
			got := lang.RelocateIncludes(tt.files, tt.dirs, "gas", before, after, moved)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRewriteIncludes(t *testing.T) {
	t.Parallel()
	src := "; \xe9 é %include \"a.inc\"\n%include 'a.inc' ; \"a.inc\"\r\n  %INCLUDE \"a.inc\"\n%include \"b.inc\"\n%include \"c.inc\"\n"
	got, n := lang.RewriteIncludes("main.asm", src, "nasm", map[string]string{"a.inc": "lib/é.inc", "c.inc": ""})
	assert.Equal(t, 2, n)
	assert.Equal(t, "; \xe9 é %include \"a.inc\"\n%include 'lib/é.inc' ; \"a.inc\"\r\n  %INCLUDE \"lib/é.inc\"\n%include \"b.inc\"\n%include \"c.inc\"\n", got)
}
