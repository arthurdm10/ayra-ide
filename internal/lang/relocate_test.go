package lang_test

import (
	"cmp"
	"fmt"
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
		binaries []string // files on disk that are no source
		asm      string   // assembler, "gas" if empty
		skipped  []string // "source:line:target" of the lines reported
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
			want: edits{}, skipped: []string{"main.s:1:lib.inc"},
		},
		{
			name:     "incbin of a binary",
			files:    map[string]string{"main.s": "a: .INCBIN \"blob.bin\", 2, 3\n"},
			binaries: []string{"blob.bin"},
			old:      "blob.bin", new: "data/blob.bin",
			want: edits{"main.s": {"blob.bin": "data/blob.bin"}},
		},
		{
			name:     "NASM incbin after a label without a colon",
			files:    map[string]string{"main.asm": "blob incbin `blob.bin`,2\n"},
			binaries: []string{"blob.bin"},
			old:      "blob.bin", new: "b.bin", asm: "nasm",
			want: edits{"main.asm": {"blob.bin": "b.bin"}},
		},
		{
			name:     "incbin is searched from the main source",
			files:    map[string]string{"main.s": inc("lib/a.inc"), "lib/a.inc": ".incbin \"blob.bin\"\n"},
			binaries: []string{"blob.bin", "lib/blob.bin"},
			old:      "blob.bin", new: "b.bin",
			want: edits{"lib/a.inc": {"blob.bin": "b.bin"}},
		},
		{
			name:     "incbin in a comment or literal",
			files:    map[string]string{"main.s": "# .incbin \"x.bin\"\n.ascii \".incbin \\\"x.bin\\\"\"\n"},
			binaries: []string{"x.bin"},
			old:      "x.bin", new: "y.bin",
			want: edits{},
		},
		{
			name: "an incbin does not make a source an included one",
			files: map[string]string{
				"a.s": ".incbin \"src/b.s\"\n", "src/b.s": inc("x.inc"), "src/x.inc": "",
			},
			old: "src/x.inc", new: "src/y.inc",
			want: edits{"src/b.s": {"x.inc": "y.inc"}},
		},
		{
			name: "main sources reach different files through a shared line",
			files: map[string]string{
				"a/main.s": inc("../common.inc"), "b/main.s": inc("../common.inc"),
				"common.inc": "nop\n" + inc("x.inc"), "a/x.inc": "", "b/x.inc": "",
			},
			old: "b/x.inc", new: "b/y.inc",
			want: edits{}, skipped: []string{"common.inc:2:x.inc"},
		},
		{
			name: "a move that no main source notices is not reported",
			files: map[string]string{
				"a/main.s": inc("../common.inc"), "b/main.s": inc("../common.inc"),
				"common.inc": inc("x.inc"), "a/x.inc": "", "b/x.inc": "", "o.inc": "",
			},
			old: "o.inc", new: "p.inc",
			want: edits{},
		},
		{
			name: "the path that serves every main source is no one's first choice",
			files: map[string]string{
				"src/a.s": inc("../shared.inc"), "tools/b.s": inc("../shared.inc"),
				"shared.inc": inc("../lib/x.inc"), "lib/x.inc": "",
			},
			old: "src/a.s", new: "deep/er/a.s",
			want: edits{"deep/er/a.s": {"../shared.inc": "../../shared.inc"}, "shared.inc": {"../lib/x.inc": "lib/x.inc"}},
		},
		{
			name: "one rewrite serves every main source",
			files: map[string]string{
				"src/a.s": inc("../shared.inc"), "src/b.s": inc("../shared.inc"),
				"shared.inc": inc("lib.inc"), "src/lib.inc": "",
			},
			old: "src/a.s", new: "a.s",
			want: edits{"a.s": {"../shared.inc": "shared.inc"}, "shared.inc": {"lib.inc": "src/lib.inc"}},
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
			disk := slices.AppendSeq(slices.Clone(tt.binaries), maps.Keys(tt.files))
			before := func(p string) bool { return slices.Contains(disk, p) }
			after := func(p string) bool {
				return slices.ContainsFunc(disk, func(f string) bool { return moved(f) == p })
			}
			got, skipped := lang.RelocateIncludes(tt.files, tt.dirs, nil, cmp.Or(tt.asm, "gas"), before, after, moved)
			assert.Equal(t, tt.want, got)
			var lines []string
			for _, s := range skipped {
				lines = append(lines, fmt.Sprintf("%s:%d:%s", s.Source, s.Line, s.Target))
				assert.NotEmpty(t, s.Reason)
			}
			assert.Equal(t, tt.skipped, lines)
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

func TestRewriteIncbin(t *testing.T) {
	t.Parallel()
	to := map[string]string{"a.bin": "d/a.bin"}
	for _, tt := range []struct{ assembler, src, want string }{
		{
			"gas",
			"x: y: .incbin \"a.bin\",,3 # \"a.bin\"\n.include \"a.bin\"; .incbin\"a.bin\" , 2\n.incbin 'a.bin'\n",
			"x: y: .incbin \"d/a.bin\",,3 # \"a.bin\"\n.include \"d/a.bin\"; .incbin\"d/a.bin\" , 2\n.incbin 'a.bin'\n",
		},
		{
			"nasm",
			"x: incbin 'a.bin',2,3 ; incbin \"a.bin\"\n.l INCBIN `a.bin`\ndb \"incbin 'a.bin'\"\n",
			"x: incbin 'd/a.bin',2,3 ; incbin \"a.bin\"\n.l INCBIN `d/a.bin`\ndb \"incbin 'a.bin'\"\n",
		},
	} {
		got, n := lang.RewriteIncludes("main", tt.src, tt.assembler, to)
		assert.Equal(t, tt.want, got, tt.assembler)
		assert.Positive(t, n, tt.assembler)
	}
}
