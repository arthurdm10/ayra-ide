package toolchain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultSourceNonEmpty(t *testing.T) {
	if !strings.Contains(DefaultSource(KindGAS), ".intel_syntax noprefix") {
		t.Fatalf("expected GAS default source to use Intel syntax")
	}
	if !strings.Contains(DefaultSource(KindNASM), "section .text") {
		t.Fatalf("expected NASM default source to declare section .text")
	}
}

func TestTemplatesCatalog(t *testing.T) {
	got := Templates()
	if len(got) != 6 {
		t.Fatalf("expected 6 templates, got %d", len(got))
	}

	seenIDs := make(map[string]struct{}, len(got))
	for _, tmpl := range got {
		if tmpl.ID == "" || tmpl.Name == "" || tmpl.Source == "" || tmpl.DefaultFile == "" {
			t.Fatalf("template has empty required field: %+v", tmpl)
		}
		if _, dup := seenIDs[tmpl.ID]; dup {
			t.Fatalf("duplicate template ID %q", tmpl.ID)
		}
		seenIDs[tmpl.ID] = struct{}{}

		lookedUp, ok := TemplateByID(tmpl.ID)
		if !ok {
			t.Fatalf("TemplateByID(%q) returned ok=false", tmpl.ID)
		}
		if lookedUp != tmpl {
			t.Fatalf("TemplateByID(%q) mismatch: got %+v, want %+v", tmpl.ID, lookedUp, tmpl)
		}
	}

	if _, ok := TemplateByID("does-not-exist"); ok {
		t.Fatalf("expected TemplateByID for unknown ID to return false")
	}

	expectations := []struct {
		id          string
		kind        Kind
		entrySymbol string
		linkLibc    bool
		defaultFile string
	}{
		{"gas-start", KindGAS, "_start", false, "main.s"},
		{"gas-main", KindGAS, "main", true, "main.s"},
		{"nasm-start", KindNASM, "_start", false, "main.asm"},
		{"nasm-main", KindNASM, "main", true, "main.asm"},
		{"gas-scratch", KindGAS, "_start", false, "scratch.s"},
		{"nasm-scratch", KindNASM, "_start", false, "scratch.asm"},
	}
	for _, exp := range expectations {
		tmpl, ok := TemplateByID(exp.id)
		if !ok {
			t.Fatalf("missing expected template %q", exp.id)
		}
		if tmpl.Kind != exp.kind || tmpl.EntrySymbol != exp.entrySymbol || tmpl.LinkLibc != exp.linkLibc || tmpl.DefaultFile != exp.defaultFile {
			t.Fatalf("template %q metadata mismatch: got %+v, want %+v", exp.id, tmpl, exp)
		}
	}

	gasStart, _ := TemplateByID("gas-start")
	nasmStart, _ := TemplateByID("nasm-start")
	if DefaultSource(KindGAS) != gasStart.Source {
		t.Fatalf("DefaultSource(KindGAS) does not match gas-start template")
	}
	if DefaultSource(KindNASM) != nasmStart.Source {
		t.Fatalf("DefaultSource(KindNASM) does not match nasm-start template")
	}
	if DefaultSource(Kind("unknown")) != gasStart.Source {
		t.Fatalf("DefaultSource fallback does not match gas-start template")
	}

	// Verify Templates() returns a defensive copy.
	got[0].ID = "mutated"
	got[0].Source = "mutated"
	fresh := Templates()
	if fresh[0].ID == "mutated" || fresh[0].Source == "mutated" {
		t.Fatalf("Templates() did not return a defensive copy")
	}
}

func TestResolveIncludeDirs(t *testing.T) {
	root := filepath.Join(string(os.PathSeparator), "workspace")
	srcPath := filepath.Join(root, "src", "main.s")
	absExtra := filepath.Join(string(os.PathSeparator), "opt", "asm-inc")

	tests := []struct {
		name string
		req  BuildRequest
		want []string
	}{
		{
			name: "empty request",
			req:  BuildRequest{},
			want: nil,
		},
		{
			name: "dedup order relative join and whitespace skip",
			req: BuildRequest{
				SourcePath: srcPath,
				WorkDir:    root,
				IncludePaths: []string{
					"",
					"   ",
					"inc",
					"src",
					filepath.Join(".", "inc", "..", "inc"),
					absExtra,
					absExtra + string(os.PathSeparator),
				},
			},
			want: []string{
				filepath.Join(root, "src"),
				root,
				filepath.Join(root, "inc"),
				absExtra,
			},
		},
		{
			name: "relative include without workdir stays cleaned relative",
			req: BuildRequest{
				IncludePaths: []string{" ./inc/ ", "inc"},
			},
			want: []string{"inc"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveIncludeDirs(tc.req)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("resolveIncludeDirs: got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestFormatIncludeArgs(t *testing.T) {
	sep := string(os.PathSeparator)
	dirA := filepath.Join(sep, "workspace", "inc")
	dirB := filepath.Join(sep, "workspace", "src") + sep

	tests := []struct {
		name string
		kind Kind
		dirs []string
		want []string
	}{
		{
			name: "empty dirs",
			kind: KindGAS,
			dirs: nil,
			want: nil,
		},
		{
			name: "gas emits plain -I pairs",
			kind: KindGAS,
			dirs: []string{dirA, dirB},
			want: []string{"-I", dirA, "-I", dirB},
		},
		{
			name: "nasm ensures single trailing separator",
			kind: KindNASM,
			dirs: []string{dirA, dirB},
			want: []string{"-I", dirA + sep, "-I", dirB},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatIncludeArgs(tc.kind, tc.dirs)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("formatIncludeArgs(%q): got %#v, want %#v", tc.kind, got, tc.want)
			}
		})
	}
}

func TestTempSourceName(t *testing.T) {
	tests := []struct {
		name       string
		sourcePath string
		ext        string
		want       string
	}{
		{name: "empty", sourcePath: "", ext: ".s", want: "main.s"},
		{name: "whitespace", sourcePath: "   ", ext: ".s", want: "main.s"},
		{name: "dot", sourcePath: ".", ext: ".s", want: "main.s"},
		{name: "dotdot", sourcePath: "..", ext: ".s", want: "main.s"},
		{name: "collides with binary main", sourcePath: "main", ext: ".s", want: "main.s"},
		{name: "collides with object main.o", sourcePath: "main.o", ext: ".s", want: "main.s"},
		{name: "path ending in main.o", sourcePath: filepath.Join("dir", "main.o"), ext: ".asm", want: "main.asm"},
		{name: "collides with listing main.lst", sourcePath: "main.lst", ext: ".s", want: "main.s"},
		{name: "collides with bundled include dir", sourcePath: "_asmide_inc", ext: ".asm", want: "main.asm"},
		{name: "collides with expanded copy", sourcePath: "asm-ide-expanded.s", ext: ".s", want: "main.s"},
		{name: "collides with rr trace", sourcePath: "rr-trace", ext: ".s", want: "main.s"},
		{name: "valid nested path", sourcePath: "foo/bar.s", ext: ".s", want: "bar.s"},
		{name: "valid path with surrounding spaces", sourcePath: "  foo/bar.s  ", ext: ".s", want: "bar.s"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tempSourceName(tc.sourcePath, tc.ext); got != tc.want {
				t.Fatalf("tempSourceName(%q, %q): got %q, want %q", tc.sourcePath, tc.ext, got, tc.want)
			}
		})
	}
}

func TestRunEmptyBinaryPath(t *testing.T) {
	if _, err := Run(t.Context(), "", time.Second); err == nil {
		t.Fatalf("expected error for empty binary path")
	}
}

func TestBuildResultCleanupNilAndEmpty(t *testing.T) {
	var nilRes *BuildResult
	if err := nilRes.Cleanup(); err != nil {
		t.Fatalf("nil Cleanup returned error: %v", err)
	}
	if err := (&BuildResult{}).Cleanup(); err != nil {
		t.Fatalf("empty WorkDir Cleanup returned error: %v", err)
	}
}

func TestLimitedBufferCap(t *testing.T) {
	b := &limitedBuffer{limit: 8}
	n, err := b.Write([]byte("hello"))
	if err != nil || n != 5 || b.truncated {
		t.Fatalf("unexpected first write: n=%d err=%v truncated=%v", n, err, b.truncated)
	}
	n, err = b.Write([]byte(" world!!!"))
	if err != nil || n != 9 || !b.truncated {
		t.Fatalf("unexpected second write: n=%d err=%v truncated=%v", n, err, b.truncated)
	}
	if got := b.String(); got != "hello wo" {
		t.Fatalf("got %q, want %q", got, "hello wo")
	}
}
