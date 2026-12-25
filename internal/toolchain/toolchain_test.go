package toolchain

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDefaultSourceNonEmpty(t *testing.T) {
	require.Contains(t, DefaultSource(KindGAS), ".intel_syntax noprefix", "expected GAS default source to use Intel syntax")
	require.Contains(t, DefaultSource(KindNASM), "section .text", "expected NASM default source to declare section .text")
}

func TestTemplatesCatalog(t *testing.T) {
	got := Templates()
	require.Len(t, got, 6, "expected 6 templates")

	seenIDs := make(map[string]struct{}, len(got))
	for _, tmpl := range got {
		require.NotEmpty(t, tmpl.ID, "template has empty required field")
		require.NotEmpty(t, tmpl.Name, "template has empty required field")
		require.NotEmpty(t, tmpl.Source, "template has empty required field")
		require.NotEmpty(t, tmpl.DefaultFile, "template has empty required field")
		_, dup := seenIDs[tmpl.ID]
		require.False(t, dup, "duplicate template ID %q", tmpl.ID)
		seenIDs[tmpl.ID] = struct{}{}

		lookedUp, ok := TemplateByID(tmpl.ID)
		require.True(t, ok, "TemplateByID(%q) returned ok=false", tmpl.ID)
		require.Equal(t, tmpl, lookedUp, "TemplateByID(%q) mismatch", tmpl.ID)
	}

	_, ok := TemplateByID("does-not-exist")
	require.False(t, ok, "expected TemplateByID for unknown ID to return false")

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
		require.True(t, ok, "missing expected template %q", exp.id)
		require.Equal(t, exp.kind, tmpl.Kind, "template %q metadata mismatch", exp.id)
		require.Equal(t, exp.entrySymbol, tmpl.EntrySymbol, "template %q metadata mismatch", exp.id)
		require.Equal(t, exp.linkLibc, tmpl.LinkLibc, "template %q metadata mismatch", exp.id)
		require.Equal(t, exp.defaultFile, tmpl.DefaultFile, "template %q metadata mismatch", exp.id)
	}

	gasStart, _ := TemplateByID("gas-start")
	nasmStart, _ := TemplateByID("nasm-start")
	require.Equal(t, gasStart.Source, DefaultSource(KindGAS), "DefaultSource(KindGAS) does not match gas-start template")
	require.Equal(t, nasmStart.Source, DefaultSource(KindNASM), "DefaultSource(KindNASM) does not match nasm-start template")
	require.Equal(t, gasStart.Source, DefaultSource(Kind("unknown")), "DefaultSource fallback does not match gas-start template")

	// Verify Templates() returns a defensive copy.
	got[0].ID = "mutated"
	got[0].Source = "mutated"
	fresh := Templates()
	require.NotEqual(t, "mutated", fresh[0].ID, "Templates() did not return a defensive copy")
	require.NotEqual(t, "mutated", fresh[0].Source, "Templates() did not return a defensive copy")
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
			require.True(t, slices.Equal(got, tc.want), "resolveIncludeDirs: got %#v, want %#v", got, tc.want)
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
			require.True(t, slices.Equal(got, tc.want), "formatIncludeArgs(%q): got %#v, want %#v", tc.kind, got, tc.want)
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
			require.Equal(t, tc.want, tempSourceName(tc.sourcePath, tc.ext), "tempSourceName(%q, %q)", tc.sourcePath, tc.ext)
		})
	}
}

func TestRunEmptyBinaryPath(t *testing.T) {
	_, err := Run(t.Context(), "", time.Second)
	require.Error(t, err, "expected error for empty binary path")
}

func TestBuildResultCleanupNilAndEmpty(t *testing.T) {
	var nilRes *BuildResult
	require.NoError(t, nilRes.Cleanup(), "nil Cleanup returned error")
	require.NoError(t, (&BuildResult{}).Cleanup(), "empty WorkDir Cleanup returned error")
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
	require.Equal(t, "hello wo", b.String())
}
