package workspace_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"asm-ide/internal/workspace"
)

func TestSafeJoinPreventsTraversal(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	// Create valid nested directory/file inside root and a target file outside root.
	subDir := filepath.Join(root, "src", "arch")
	require.NoError(t, os.MkdirAll(subDir, 0o755), "mkdir subDir")
	mainFile := filepath.Join(subDir, "main.s")
	require.NoError(t, os.WriteFile(mainFile, []byte(".global _start\n"), 0o644), "write mainFile")
	outsideFile := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("secret"), 0o644), "write outsideFile")
	outsideSub := filepath.Join(outside, "sub")
	require.NoError(t, os.MkdirAll(outsideSub, 0o755), "mkdir outsideSub")

	// Symlink inside root pointing inside root.
	goodLink := filepath.Join(root, "entry.s")
	require.NoError(t, os.Symlink(filepath.Join("src", "arch", "main.s"), goodLink), "symlink goodLink")
	// Multi-level in-root symlink chain (chain_a -> chain_b -> src/arch/main.s).
	require.NoError(t, os.Symlink(filepath.Join("src", "arch", "main.s"), filepath.Join(root, "chain_b")), "symlink chain_b")
	require.NoError(t, os.Symlink("chain_b", filepath.Join(root, "chain_a")), "symlink chain_a")
	// Symlink pointing outside root (existing target).
	escapeLink := filepath.Join(root, "escape.s")
	require.NoError(t, os.Symlink(outsideFile, escapeLink), "symlink escapeLink")
	// Symlink directory pointing outside root (<outside>/sub).
	escapeDirLink := filepath.Join(root, "escape_dir")
	require.NoError(t, os.Symlink(outsideSub, escapeDirLink), "symlink escapeDirLink")
	// Relative <symlink>/.. escape: pwn -> escape_dir/../secret.txt.
	require.NoError(t, os.Symlink("escape_dir/../secret.txt", filepath.Join(root, "pwn")), "symlink pwn")
	// Absolute <root>/<symlink>/.. escape: pwn2 -> <root>/escape_dir/../secret.txt.
	require.NoError(t, os.Symlink(filepath.Join(root, "escape_dir")+"/../secret.txt", filepath.Join(root, "pwn2")), "symlink pwn2")
	// Self-referencing symlink + escape via ..: self -> ., pwn3 -> self/../outside.txt.
	require.NoError(t, os.Symlink(".", filepath.Join(root, "self")), "symlink self")
	require.NoError(t, os.Symlink("self/../outside.txt", filepath.Join(root, "pwn3")), "symlink pwn3")
	// Broken symlink pointing outside root (absolute).
	brokenAbsEscape := filepath.Join(root, "broken_abs.s")
	require.NoError(t, os.Symlink(filepath.Join(outside, "does-not-exist.s"), brokenAbsEscape), "symlink brokenAbsEscape")
	// Broken symlink pointing outside root (relative).
	brokenRelEscape := filepath.Join(root, "broken_rel.s")
	require.NoError(t, os.Symlink(filepath.Join("..", "does-not-exist.s"), brokenRelEscape), "symlink brokenRelEscape")
	// Broken symlink using non-existent dir followed by escaping ..
	require.NoError(t, os.Symlink("nonexistent/../../outside.txt", filepath.Join(root, "broken_dotdot.s")), "symlink broken_dotdot.s")
	// Broken symlink pointing inside root (allowed since target stays within root).
	brokenInside := filepath.Join(root, "broken_inside.s")
	require.NoError(t, os.Symlink(filepath.Join("src", "future.s"), brokenInside), "symlink brokenInside")
	// Symlink loop inside root.
	loopA := filepath.Join(root, "loop_a")
	loopB := filepath.Join(root, "loop_b")
	require.NoError(t, os.Symlink("loop_b", loopA), "symlink loopA")
	require.NoError(t, os.Symlink("loop_a", loopB), "symlink loopB")

	evalRoot, err := filepath.EvalSymlinks(root)
	require.NoError(t, err, "eval root")

	t.Run("valid paths", func(t *testing.T) {
		tests := []struct {
			name     string
			rel      string
			wantRel  string
			wantPath string
		}{
			{
				name:     "nested existing file",
				rel:      "src/arch/main.s",
				wantRel:  "src/arch/main.s",
				wantPath: filepath.Join(evalRoot, "src", "arch", "main.s"),
			},
			{
				name:     "dot-prefixed relative path",
				rel:      "./src/arch/main.s",
				wantRel:  "src/arch/main.s",
				wantPath: filepath.Join(evalRoot, "src", "arch", "main.s"),
			},
			{
				name:     "new file in non-existent nested dir",
				rel:      "build/out/hello.s",
				wantRel:  "build/out/hello.s",
				wantPath: filepath.Join(evalRoot, "build", "out", "hello.s"),
			},
			{
				name:     "symlink inside root pointing inside root",
				rel:      "entry.s",
				wantRel:  "entry.s",
				wantPath: filepath.Join(evalRoot, "entry.s"),
			},
			{
				name:     "multi-level in-root symlink chain",
				rel:      "chain_a",
				wantRel:  "chain_a",
				wantPath: filepath.Join(evalRoot, "chain_a"),
			},
			{
				name:     "broken symlink pointing inside root",
				rel:      "broken_inside.s",
				wantRel:  "broken_inside.s",
				wantPath: filepath.Join(evalRoot, "broken_inside.s"),
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				gotAbs, gotRel, err := workspace.SafeJoin(root, tc.rel)
				require.NoError(t, err, "SafeJoin(%q, %q) unexpected error", root, tc.rel)
				assert.Equal(t, tc.wantRel, gotRel, "cleanRel")
				assert.Equal(t, tc.wantPath, gotAbs, "absPath")
			})
		}
	})

	t.Run("rejected paths", func(t *testing.T) {
		tests := []struct {
			name string
			root string
			rel  string
		}{
			{name: "empty root", root: "", rel: "main.s"},
			{name: "whitespace root", root: "   ", rel: "main.s"},
			{name: "empty rel", root: root, rel: ""},
			{name: "whitespace rel", root: root, rel: "   \t "},
			{name: "dot rel", root: root, rel: "."},
			{name: "dot slash rel", root: root, rel: "./"},
			{name: "cleans to dot", root: root, rel: "src/.."},
			{name: "parent traversal", root: root, rel: "../escape"},
			{name: "nested parent traversal", root: root, rel: "src/../../escape"},
			{name: "unix absolute path", root: root, rel: "/etc/passwd"},
			{name: "leading backslash path", root: root, rel: `\etc\passwd`},
			{name: "nul byte in rel", root: root, rel: "src/main\x00.s"},
			{name: "symlink escaping root", root: root, rel: "escape.s"},
			{name: "file under escaping dir symlink", root: root, rel: "escape_dir/new.s"},
			{name: "direct rel through escaping dir symlink with dotdot", root: root, rel: "escape_dir/../secret.txt"},
			{name: "relative symlink-dotdot bypass", root: root, rel: "pwn"},
			{name: "absolute root symlink-dotdot bypass", root: root, rel: "pwn2"},
			{name: "self symlink resolving to root itself", root: root, rel: "self"},
			{name: "self symlink-dotdot escape", root: root, rel: "pwn3"},
			{name: "broken absolute escaping symlink", root: root, rel: "broken_abs.s"},
			{name: "broken relative escaping symlink", root: root, rel: "broken_rel.s"},
			{name: "broken symlink with nonexistent dir and escaping dotdot", root: root, rel: "broken_dotdot.s"},
			{name: "child under broken escaping symlink", root: root, rel: "broken_abs.s/child.s"},
			{name: "symlink loop", root: root, rel: "loop_a"},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				gotAbs, gotRel, err := workspace.SafeJoin(tc.root, tc.rel)
				require.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "SafeJoin(%q, %q) = (%q, %q, %v), want error wrapping ErrPathOutsideRoot", tc.root, tc.rel, gotAbs, gotRel, err)
			})
		}
	})

	t.Run("symlinked workspace root and non-existent root", func(t *testing.T) {
		parent := t.TempDir()
		realRoot := filepath.Join(parent, "real_ws")
		require.NoError(t, os.MkdirAll(filepath.Join(realRoot, "sub"), 0o755), "mkdir realRoot/sub")
		require.NoError(t, os.WriteFile(filepath.Join(realRoot, "main.s"), []byte("nop\n"), 0o644), "write main.s")
		require.NoError(t, os.WriteFile(filepath.Join(realRoot, "sub", "a.s"), []byte("ret\n"), 0o644), "write sub/a.s")

		linkRoot := filepath.Join(parent, "link_ws")
		require.NoError(t, os.Symlink(realRoot, linkRoot), "symlink linkRoot")
		// Absolute symlink pointing through linkRoot into sub/a.s.
		require.NoError(t, os.Symlink(filepath.Join(linkRoot, "sub", "a.s"), filepath.Join(realRoot, "abs_via_link.s")), "symlink abs_via_link.s")

		evalRealRoot, err := filepath.EvalSymlinks(realRoot)
		require.NoError(t, err, "eval realRoot")

		gotAbs, gotRel, err := workspace.SafeJoin(linkRoot, "main.s")
		require.NoError(t, err, "SafeJoin(linkRoot, main.s)")
		assert.Equal(t, filepath.Join(evalRealRoot, "main.s"), gotAbs, "SafeJoin(linkRoot, main.s)")
		assert.Equal(t, "main.s", gotRel, "SafeJoin(linkRoot, main.s)")

		gotAbs, gotRel, err = workspace.SafeJoin(linkRoot, "abs_via_link.s")
		require.NoError(t, err, "SafeJoin(linkRoot, abs_via_link.s)")
		assert.Equal(t, filepath.Join(evalRealRoot, "abs_via_link.s"), gotAbs, "SafeJoin(linkRoot, abs_via_link.s)")
		assert.Equal(t, "abs_via_link.s", gotRel, "SafeJoin(linkRoot, abs_via_link.s)")

		tree, err := workspace.ScanTree(linkRoot)
		require.NoError(t, err, "ScanTree(linkRoot)")
		assert.Equal(t, "link_ws", tree.Name, "ScanTree(linkRoot)")
		for _, name := range []string{"main.s", "a.s", "abs_via_link.s"} {
			assert.True(t, containsFile(tree, name), "ScanTree(linkRoot) missing %s: %+v", name, tree)
		}

		// Non-existent root directory should still allow valid relative paths and reject traversal.
		missingRoot := filepath.Join(parent, "does-not-exist-yet")
		evalParent, err := filepath.EvalSymlinks(parent)
		require.NoError(t, err, "eval parent")
		gotAbs, gotRel, err = workspace.SafeJoin(missingRoot, "src/main.s")
		require.NoError(t, err, "SafeJoin(missingRoot, src/main.s)")
		wantMissingAbs := filepath.Join(evalParent, "does-not-exist-yet", "src", "main.s")
		assert.Equal(t, wantMissingAbs, gotAbs, "SafeJoin(missingRoot, src/main.s)")
		assert.Equal(t, "src/main.s", gotRel, "SafeJoin(missingRoot, src/main.s)")
		_, _, err = workspace.SafeJoin(missingRoot, "../escape.s")
		assert.ErrorIs(t, err, workspace.ErrPathOutsideRoot, "SafeJoin(missingRoot, ../escape.s) err = %v, want ErrPathOutsideRoot", err)
	})
}

func TestProjectConfigLoadSaveRoundTrip(t *testing.T) {
	t.Run("missing file returns empty config without error or warnings", func(t *testing.T) {
		root := t.TempDir()
		cfg, warnings, err := workspace.LoadProjectConfig(root)
		require.NoError(t, err, "LoadProjectConfig missing file error")
		assert.Empty(t, warnings, "warnings = %v, want none", warnings)
		assert.Empty(t, cfg.Assembler, "unexpected non-zero config: %+v", cfg)
		assert.Empty(t, cfg.EntryFile, "unexpected non-zero config: %+v", cfg)
		assert.False(t, cfg.LinkLibc, "unexpected non-zero config: %+v", cfg)
		assert.Empty(t, cfg.IncludePaths, "unexpected non-zero config: %+v", cfg)
		assert.Empty(t, cfg.Args, "unexpected non-zero config: %+v", cfg)
	})

	t.Run("malformed JSON returns warning without error", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, workspace.ProjectFileName), []byte("{bad json"), 0o644), "write malformed config")
		cfg, warnings, err := workspace.LoadProjectConfig(root)
		require.NoError(t, err, "LoadProjectConfig malformed JSON returned error")
		require.NotEmpty(t, warnings, "expected non-empty warnings for malformed JSON")
		assert.Empty(t, cfg.Assembler, "expected zero config on malformed JSON")
		assert.Empty(t, cfg.EntryFile, "expected zero config on malformed JSON")
	})

	t.Run("valid save and load round-trip with deterministic indented JSON", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755), "mkdir src")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "inc"), 0o755), "mkdir inc")

		want := workspace.ProjectConfig{
			Assembler:      "NASM",
			EntryFile:      "./src/main.asm",
			IncludePaths:   []string{".", "inc", "./inc", " "},
			Args:           []string{"--flag", "", "value"},
			ExtraAsmFlags:  []string{"-DDEBUG=1", "", "  "},
			ExtraLinkFlags: []string{"-z", "noexecstack", ""},
			LinkLibc:       true,
		}

		require.NoError(t, workspace.SaveProjectConfig(root, want), "SaveProjectConfig")

		raw, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
		require.NoError(t, err, "read saved .asmide.json")
		text := string(raw)
		assert.True(t, strings.HasSuffix(text, "\n"), "saved JSON missing trailing newline")
		assert.Contains(t, text, "\n  \"assembler\": \"nasm\"", "saved JSON not indented or assembler not normalized")

		got, warnings, err := workspace.LoadProjectConfig(root)
		require.NoError(t, err, "LoadProjectConfig")
		assert.Empty(t, warnings, "unexpected warnings")
		assert.Equal(t, "nasm", got.Assembler)
		assert.Equal(t, "src/main.asm", got.EntryFile)
		assert.Equal(t, []string{".", "inc"}, got.IncludePaths, "IncludePaths = %v, want [. inc]", got.IncludePaths)
		assert.Equal(t, []string{"--flag", "", "value"}, got.Args, "Args = %v, want [--flag \"\" value]", got.Args)
		assert.Equal(t, []string{"-DDEBUG=1"}, got.ExtraAsmFlags, "ExtraAsmFlags = %v, want [-DDEBUG=1]", got.ExtraAsmFlags)
		assert.Equal(t, []string{"-z", "noexecstack"}, got.ExtraLinkFlags, "ExtraLinkFlags = %v, want [-z noexecstack]", got.ExtraLinkFlags)
		assert.True(t, got.LinkLibc, "LinkLibc = false, want true")

		// Verify Clone creates independent slices.
		cloned := got.Clone()
		cloned.IncludePaths[0] = "mutated"
		cloned.Args[0] = "mutated"
		cloned.ExtraAsmFlags[0] = "mutated"
		cloned.ExtraLinkFlags[0] = "mutated"
		assert.Equal(t, ".", got.IncludePaths[0], "Clone did not deep-copy IncludePaths")
		assert.Equal(t, "--flag", got.Args[0], "Clone did not deep-copy Args")
		assert.Equal(t, "-DDEBUG=1", got.ExtraAsmFlags[0], "Clone did not deep-copy ExtraAsmFlags")
		assert.Equal(t, "-z", got.ExtraLinkFlags[0], "Clone did not deep-copy ExtraLinkFlags")
	})

	t.Run("link_libc false is omitted via omitzero", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "gas", LinkLibc: false}), "SaveProjectConfig")
		raw, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
		require.NoError(t, err, "read saved .asmide.json")
		assert.NotContains(t, string(raw), "link_libc", "expected link_libc=false to be omitted")
	})

	t.Run("invalid assembler and escaping paths produce warnings and are sanitized", func(t *testing.T) {
		root := t.TempDir()
		rawJSON := `{
  "assembler": "fasm",
  "entry_file": "../outside.s",
  "include_paths": [".", "../escape", "/etc", "inc", "inc"]
}`
		require.NoError(t, os.WriteFile(filepath.Join(root, workspace.ProjectFileName), []byte(rawJSON), 0o644), "write .asmide.json")

		cfg, warnings, err := workspace.LoadProjectConfig(root)
		require.NoError(t, err, "LoadProjectConfig")
		assert.Empty(t, cfg.Assembler)
		assert.Empty(t, cfg.EntryFile)
		assert.Equal(t, []string{".", "inc"}, cfg.IncludePaths, "IncludePaths = %v, want [. inc]", cfg.IncludePaths)
		assert.GreaterOrEqual(t, len(warnings), 4, "expected at least 4 warnings (assembler, entry_file, 2 bad includes), got %d: %v", len(warnings), warnings)
	})

	t.Run("normalize with empty root still rejects escaping paths", func(t *testing.T) {
		cfg, warnings := workspace.NormalizeProjectConfig("", workspace.ProjectConfig{
			Assembler:    "GAS",
			EntryFile:    "../bad.s",
			IncludePaths: []string{".", "inc", "/abs", "../up"},
		})
		assert.Equal(t, "gas", cfg.Assembler, "Assembler = %q, want gas", cfg.Assembler)
		assert.Empty(t, cfg.EntryFile)
		assert.Equal(t, []string{".", "inc"}, cfg.IncludePaths, "IncludePaths = %v, want [. inc]", cfg.IncludePaths)
		assert.GreaterOrEqual(t, len(warnings), 3, "expected at least 3 warnings, got %v", warnings)
	})

	t.Run("oversized .asmide.json is rejected with ErrFileTooLarge", func(t *testing.T) {
		root := t.TempDir()
		oversized := make([]byte, (1<<20)+16)
		for i := range oversized {
			oversized[i] = ' '
		}
		require.NoError(t, os.WriteFile(filepath.Join(root, workspace.ProjectFileName), oversized, 0o644), "write oversized config")

		_, _, err := workspace.LoadProjectConfig(root)
		require.ErrorIs(t, err, workspace.ErrFileTooLarge, "LoadProjectConfig oversized err = %v, want ErrFileTooLarge", err)
	})

	t.Run("save preserves existing regular file permissions and defaults to 0644", func(t *testing.T) {
		root := t.TempDir()
		cfgPath := filepath.Join(root, workspace.ProjectFileName)

		require.NoError(t, workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "gas"}), "SaveProjectConfig initial")
		st, err := os.Stat(cfgPath)
		require.NoError(t, err, "stat initial .asmide.json")
		assert.Equal(t, os.FileMode(0o644), st.Mode().Perm(), "initial mode")

		require.NoError(t, os.Chmod(cfgPath, 0o600), "chmod 0600")
		require.NoError(t, workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "nasm"}), "SaveProjectConfig overwrite")
		st, err = os.Stat(cfgPath)
		require.NoError(t, err, "stat overwritten .asmide.json")
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), "overwritten mode")
	})

	t.Run("escaping symlink or directory .asmide.json is rejected", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		outsideCfg := filepath.Join(outside, "external.json")
		require.NoError(t, os.WriteFile(outsideCfg, []byte(`{"assembler":"gas"}`), 0o644), "write outsideCfg")
		require.NoError(t, os.Symlink(outsideCfg, filepath.Join(root, workspace.ProjectFileName)), "symlink .asmide.json")
		_, _, err := workspace.LoadProjectConfig(root)
		assert.Error(t, err, "LoadProjectConfig accepted escaping symlink .asmide.json, want error")

		dirRoot := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dirRoot, workspace.ProjectFileName), 0o755), "mkdir .asmide.json")
		_, _, err = workspace.LoadProjectConfig(dirRoot)
		assert.Error(t, err, "LoadProjectConfig accepted directory .asmide.json, want error")
	})
}

func TestIsAssemblyFile(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "main.s", want: true},
		{name: "start.S", want: true},
		{name: "boot.asm", want: true},
		{name: "BOOT.ASM", want: true},
		{name: "defs.inc", want: true},
		{name: "DEFS.INC", want: true},
		{name: "dir/sub/file.Asm", want: true},
		{name: "main.c", want: false},
		{name: "notes.txt", want: false},
		{name: ".asmide.json", want: false},
		{name: "main.o", want: false},
		{name: "", want: false},
	}

	for _, tc := range tests {
		assert.Equal(t, tc.want, workspace.IsAssemblyFile(tc.name), "IsAssemblyFile(%q)", tc.name)
	}
}

func TestScanTreeOrderingFiltersAndBounds(t *testing.T) {
	t.Run("ordering filters symlinks and clone independence", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()

		// Ignored directories should not appear.
		for _, ignored := range []string{".git", ".hg", ".svn", "node_modules", ".cache", "target", "dist", "__pycache__"} {
			dir := filepath.Join(root, ignored)
			require.NoError(t, os.MkdirAll(dir, 0o755), "mkdir %s", ignored)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "ignored.s"), []byte(""), 0o644), "write ignored file")
		}

		// Regular subdirectories and files to verify dirs-first & case-insensitive sort.
		for _, dir := range []string{"zeta", "Alpha", "beta"} {
			require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755), "mkdir %s", dir)
		}
		files := map[string]string{
			"README.md":        "# docs",
			"main.s":           ".global _start\n",
			"alpha.asm":        "section .text\n",
			"Alpha/entry.S":    ".text\n",
			"Alpha/macros.INC": "%macro foo 0\n",
			"beta/helper.c":    "int x;\n",
			"zeta/last.s":      "nop\n",
		}
		for rel, content := range files {
			full := filepath.Join(root, filepath.FromSlash(rel))
			require.NoError(t, os.WriteFile(full, []byte(content), 0o644), "write %s", rel)
		}

		// Outside files & dirs for symlink safety tests.
		outsideFile := filepath.Join(outside, "secret.s")
		require.NoError(t, os.WriteFile(outsideFile, []byte("secret"), 0o644), "write outsideFile")
		require.NoError(t, os.Symlink(outsideFile, filepath.Join(root, "escape_file.s")), "symlink escape_file.s")
		require.NoError(t, os.Symlink(outside, filepath.Join(root, "escape_dir")), "symlink escape_dir")
		require.NoError(t, os.Symlink(filepath.Join(outside, "missing.s"), filepath.Join(root, "broken_escape.s")), "symlink broken_escape.s")
		// Symlinked directory pointing inside root (cycle/alias) must NOT be descended into.
		require.NoError(t, os.Symlink(filepath.Join(root, "Alpha"), filepath.Join(root, "beta", "link_to_alpha")), "symlink link_to_alpha")
		// Symlinked file pointing inside root is safe to include.
		require.NoError(t, os.Symlink(filepath.Join(root, "main.s"), filepath.Join(root, "link_main.s")), "symlink link_main.s")

		tree, err := workspace.ScanTree(root)
		require.NoError(t, err, "ScanTree")
		assert.Equal(t, filepath.Base(root), tree.Name, "root Name")
		assert.Empty(t, tree.RelPath, "root RelPath")
		assert.True(t, tree.IsDir, "root IsDir = false, want true")

		gotTopNames := make([]string, len(tree.Children))
		for i, c := range tree.Children {
			gotTopNames[i] = c.Name
		}
		wantTopNames := []string{"Alpha", "beta", "zeta", "alpha.asm", "link_main.s", "main.s", "README.md"}
		require.True(t, slices.Equal(gotTopNames, wantTopNames), "top-level children = %v, want %v", gotTopNames, wantTopNames)

		// Verify Alpha children, RelPath forward slashes, and IsAsm flags.
		alphaNode := tree.Children[0]
		require.True(t, alphaNode.IsDir, "Alpha node = %+v, want dir with RelPath Alpha", alphaNode)
		require.Equal(t, "Alpha", alphaNode.RelPath, "Alpha node = %+v, want dir with RelPath Alpha", alphaNode)
		require.Len(t, alphaNode.Children, 2, "Alpha children count")
		assert.Equal(t, "Alpha/entry.S", alphaNode.Children[0].RelPath, "Alpha child 0 = %+v, want Alpha/entry.S IsAsm=true", alphaNode.Children[0])
		assert.True(t, alphaNode.Children[0].IsAsm, "Alpha child 0 = %+v, want Alpha/entry.S IsAsm=true", alphaNode.Children[0])
		assert.Equal(t, "Alpha/macros.INC", alphaNode.Children[1].RelPath, "Alpha child 1 = %+v, want Alpha/macros.INC IsAsm=true", alphaNode.Children[1])
		assert.True(t, alphaNode.Children[1].IsAsm, "Alpha child 1 = %+v, want Alpha/macros.INC IsAsm=true", alphaNode.Children[1])

		// Verify beta/link_to_alpha was NOT descended into.
		betaNode := tree.Children[1]
		for _, child := range betaNode.Children {
			assert.False(t, child.Name == "link_to_alpha" && len(child.Children) > 0, "symlinked directory link_to_alpha was descended into: %+v", child.Children)
			assert.False(t, child.Name == "helper.c" && child.IsAsm, "helper.c should have IsAsm=false")
		}

		// Verify README.md IsAsm == false.
		readmeNode := tree.Children[len(tree.Children)-1]
		assert.Equal(t, "README.md", readmeNode.Name, "README.md node = %+v, want IsAsm=false", readmeNode)
		assert.False(t, readmeNode.IsAsm, "README.md node = %+v, want IsAsm=false", readmeNode)

		// Verify Clone is nil-safe and deeply independent.
		var nilNode *workspace.FileNode
		assert.Nil(t, nilNode.Clone(), "nil.Clone() != nil")
		cloned := tree.Clone()
		cloned.Children[0].Name = "mutated"
		cloned.Children[0].Children[0].Name = "mutated_child"
		if assert.Equal(t, "Alpha", tree.Children[0].Name, "Clone did not deep-copy tree") {
			assert.Equal(t, "entry.S", tree.Children[0].Children[0].Name, "Clone did not deep-copy tree")
		}
	})

	t.Run("max depth bound prevents deep descent", func(t *testing.T) {
		root := t.TempDir()
		cur := root
		for i := range 16 {
			cur = filepath.Join(cur, fmt.Sprintf("d%02d", i))
			require.NoError(t, os.MkdirAll(cur, 0o755), "mkdir depth %d", i)
		}
		require.NoError(t, os.WriteFile(filepath.Join(cur, "too_deep.s"), []byte(""), 0o644), "write too_deep.s")

		tree, err := workspace.ScanTree(root)
		require.NoError(t, err, "ScanTree")
		maxDepth := measureDepth(tree)
		assert.LessOrEqual(t, maxDepth, 12, "scanned depth = %d, want <= 12", maxDepth)
		assert.False(t, containsFile(tree, "too_deep.s"), "file beyond max depth was scanned")
	})

	t.Run("max entries bound caps total nodes", func(t *testing.T) {
		root := t.TempDir()
		for i := range 2050 {
			name := fmt.Sprintf("f%04d.s", i)
			require.NoError(t, os.WriteFile(filepath.Join(root, name), nil, 0o644), "write %s", name)
		}

		tree, err := workspace.ScanTree(root)
		require.NoError(t, err, "ScanTree")
		total := countNodes(tree) - 1 // exclude root
		assert.LessOrEqual(t, total, 2000, "scanned entries = %d, want <= 2000", total)
		assert.Equal(t, 2000, total, "scanned entries")
	})

	t.Run("non-existent or file-as-root returns error", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		_, err := workspace.ScanTree(missing)
		assert.Error(t, err, "ScanTree(%q) succeeded, want error", missing)

		fileRoot := filepath.Join(t.TempDir(), "file.s")
		require.NoError(t, os.WriteFile(fileRoot, []byte(""), 0o644), "write fileRoot")
		_, err = workspace.ScanTree(fileRoot)
		assert.Error(t, err, "ScanTree(file) succeeded, want error")

		_, err = workspace.ScanTree("")
		assert.Error(t, err, "ScanTree(\"\") succeeded, want error")
	})
}

func measureDepth(n *workspace.FileNode) int {
	if n == nil || len(n.Children) == 0 {
		return 0
	}
	best := 0
	for _, c := range n.Children {
		best = max(best, 1+measureDepth(c))
	}
	return best
}

func containsFile(n *workspace.FileNode, name string) bool {
	if n == nil {
		return false
	}
	if n.Name == name {
		return true
	}
	for _, c := range n.Children {
		if containsFile(c, name) {
			return true
		}
	}
	return false
}

func countNodes(n *workspace.FileNode) int {
	if n == nil {
		return 0
	}
	total := 1
	for _, c := range n.Children {
		total += countNodes(c)
	}
	return total
}

func TestProjectConfigTestsDir(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, workspace.SaveProjectConfig(root, workspace.ProjectConfig{TestsDir: "cases"}))
	got, warnings, err := workspace.LoadProjectConfig(root)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, "cases", got.TestsDir)
	{
		got, warnings := workspace.NormalizeProjectConfig(root, workspace.ProjectConfig{TestsDir: "./"})
		assert.Equal(t, ".", got.TestsDir, "root")
		assert.Empty(t, warnings, "root")
	}
	for _, bad := range []string{"../x", "/etc"} {
		got, warnings := workspace.NormalizeProjectConfig(root, workspace.ProjectConfig{TestsDir: bad})
		assert.Empty(t, got.TestsDir, "%q", bad)
		if assert.Len(t, warnings, 1, "%q", bad) {
			assert.Contains(t, warnings[0], "tests_dir", "%q", bad)
		}
	}
}

func TestNormalizeProjectAssembler(t *testing.T) {
	tests := []struct {
		in, want string
		warns    bool
	}{
		{"CLANG", "clang", false},
		{"nasm", "nasm", false},
		{"fasm", "", true},
	}
	for _, tt := range tests {
		got, warnings := workspace.NormalizeProjectConfig(t.TempDir(), workspace.ProjectConfig{Assembler: tt.in})
		assert.Equal(t, tt.want, got.Assembler, "assembler %q: got %q, warnings %q, want %q, warning %v", tt.in, got.Assembler, warnings, tt.want, tt.warns)
		assert.Equal(t, tt.warns, len(warnings) > 0, "assembler %q: got %q, warnings %q, want %q, warning %v", tt.in, got.Assembler, warnings, tt.want, tt.warns)
	}
}
