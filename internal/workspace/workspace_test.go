package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/workspace"
)

func TestSafeJoinPreventsTraversal(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	// Create valid nested directory/file inside root and a target file outside root.
	subDir := filepath.Join(root, "src", "arch")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subDir: %v", err)
	}
	mainFile := filepath.Join(subDir, "main.s")
	if err := os.WriteFile(mainFile, []byte(".global _start\n"), 0o644); err != nil {
		t.Fatalf("write mainFile: %v", err)
	}
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write outsideFile: %v", err)
	}
	outsideSub := filepath.Join(outside, "sub")
	if err := os.MkdirAll(outsideSub, 0o755); err != nil {
		t.Fatalf("mkdir outsideSub: %v", err)
	}

	// Symlink inside root pointing inside root.
	goodLink := filepath.Join(root, "entry.s")
	if err := os.Symlink(filepath.Join("src", "arch", "main.s"), goodLink); err != nil {
		t.Fatalf("symlink goodLink: %v", err)
	}
	// Multi-level in-root symlink chain (chain_a -> chain_b -> src/arch/main.s).
	if err := os.Symlink(filepath.Join("src", "arch", "main.s"), filepath.Join(root, "chain_b")); err != nil {
		t.Fatalf("symlink chain_b: %v", err)
	}
	if err := os.Symlink("chain_b", filepath.Join(root, "chain_a")); err != nil {
		t.Fatalf("symlink chain_a: %v", err)
	}
	// Symlink pointing outside root (existing target).
	escapeLink := filepath.Join(root, "escape.s")
	if err := os.Symlink(outsideFile, escapeLink); err != nil {
		t.Fatalf("symlink escapeLink: %v", err)
	}
	// Symlink directory pointing outside root (<outside>/sub).
	escapeDirLink := filepath.Join(root, "escape_dir")
	if err := os.Symlink(outsideSub, escapeDirLink); err != nil {
		t.Fatalf("symlink escapeDirLink: %v", err)
	}
	// Relative <symlink>/.. escape: pwn -> escape_dir/../secret.txt.
	if err := os.Symlink("escape_dir/../secret.txt", filepath.Join(root, "pwn")); err != nil {
		t.Fatalf("symlink pwn: %v", err)
	}
	// Absolute <root>/<symlink>/.. escape: pwn2 -> <root>/escape_dir/../secret.txt.
	if err := os.Symlink(filepath.Join(root, "escape_dir")+"/../secret.txt", filepath.Join(root, "pwn2")); err != nil {
		t.Fatalf("symlink pwn2: %v", err)
	}
	// Self-referencing symlink + escape via ..: self -> ., pwn3 -> self/../outside.txt.
	if err := os.Symlink(".", filepath.Join(root, "self")); err != nil {
		t.Fatalf("symlink self: %v", err)
	}
	if err := os.Symlink("self/../outside.txt", filepath.Join(root, "pwn3")); err != nil {
		t.Fatalf("symlink pwn3: %v", err)
	}
	// Broken symlink pointing outside root (absolute).
	brokenAbsEscape := filepath.Join(root, "broken_abs.s")
	if err := os.Symlink(filepath.Join(outside, "does-not-exist.s"), brokenAbsEscape); err != nil {
		t.Fatalf("symlink brokenAbsEscape: %v", err)
	}
	// Broken symlink pointing outside root (relative).
	brokenRelEscape := filepath.Join(root, "broken_rel.s")
	if err := os.Symlink(filepath.Join("..", "does-not-exist.s"), brokenRelEscape); err != nil {
		t.Fatalf("symlink brokenRelEscape: %v", err)
	}
	// Broken symlink using non-existent dir followed by escaping ..
	if err := os.Symlink("nonexistent/../../outside.txt", filepath.Join(root, "broken_dotdot.s")); err != nil {
		t.Fatalf("symlink broken_dotdot.s: %v", err)
	}
	// Broken symlink pointing inside root (allowed since target stays within root).
	brokenInside := filepath.Join(root, "broken_inside.s")
	if err := os.Symlink(filepath.Join("src", "future.s"), brokenInside); err != nil {
		t.Fatalf("symlink brokenInside: %v", err)
	}
	// Symlink loop inside root.
	loopA := filepath.Join(root, "loop_a")
	loopB := filepath.Join(root, "loop_b")
	if err := os.Symlink("loop_b", loopA); err != nil {
		t.Fatalf("symlink loopA: %v", err)
	}
	if err := os.Symlink("loop_a", loopB); err != nil {
		t.Fatalf("symlink loopB: %v", err)
	}

	evalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("eval root: %v", err)
	}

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
				if err != nil {
					t.Fatalf("SafeJoin(%q, %q) unexpected error: %v", root, tc.rel, err)
				}
				if gotRel != tc.wantRel {
					t.Errorf("cleanRel = %q, want %q", gotRel, tc.wantRel)
				}
				if gotAbs != tc.wantPath {
					t.Errorf("absPath = %q, want %q", gotAbs, tc.wantPath)
				}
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
				if !errors.Is(err, workspace.ErrPathOutsideRoot) {
					t.Fatalf("SafeJoin(%q, %q) = (%q, %q, %v), want error wrapping ErrPathOutsideRoot",
						tc.root, tc.rel, gotAbs, gotRel, err)
				}
			})
		}
	})

	t.Run("symlinked workspace root and non-existent root", func(t *testing.T) {
		parent := t.TempDir()
		realRoot := filepath.Join(parent, "real_ws")
		if err := os.MkdirAll(filepath.Join(realRoot, "sub"), 0o755); err != nil {
			t.Fatalf("mkdir realRoot/sub: %v", err)
		}
		if err := os.WriteFile(filepath.Join(realRoot, "main.s"), []byte("nop\n"), 0o644); err != nil {
			t.Fatalf("write main.s: %v", err)
		}
		if err := os.WriteFile(filepath.Join(realRoot, "sub", "a.s"), []byte("ret\n"), 0o644); err != nil {
			t.Fatalf("write sub/a.s: %v", err)
		}

		linkRoot := filepath.Join(parent, "link_ws")
		if err := os.Symlink(realRoot, linkRoot); err != nil {
			t.Fatalf("symlink linkRoot: %v", err)
		}
		// Absolute symlink pointing through linkRoot into sub/a.s.
		if err := os.Symlink(filepath.Join(linkRoot, "sub", "a.s"), filepath.Join(realRoot, "abs_via_link.s")); err != nil {
			t.Fatalf("symlink abs_via_link.s: %v", err)
		}

		evalRealRoot, err := filepath.EvalSymlinks(realRoot)
		if err != nil {
			t.Fatalf("eval realRoot: %v", err)
		}

		gotAbs, gotRel, err := workspace.SafeJoin(linkRoot, "main.s")
		if err != nil {
			t.Fatalf("SafeJoin(linkRoot, main.s): %v", err)
		}
		if gotAbs != filepath.Join(evalRealRoot, "main.s") || gotRel != "main.s" {
			t.Errorf("SafeJoin(linkRoot, main.s) = (%q, %q), want (%q, %q)",
				gotAbs, gotRel, filepath.Join(evalRealRoot, "main.s"), "main.s")
		}

		gotAbs, gotRel, err = workspace.SafeJoin(linkRoot, "abs_via_link.s")
		if err != nil {
			t.Fatalf("SafeJoin(linkRoot, abs_via_link.s): %v", err)
		}
		if gotAbs != filepath.Join(evalRealRoot, "abs_via_link.s") || gotRel != "abs_via_link.s" {
			t.Errorf("SafeJoin(linkRoot, abs_via_link.s) = (%q, %q), want (%q, %q)",
				gotAbs, gotRel, filepath.Join(evalRealRoot, "abs_via_link.s"), "abs_via_link.s")
		}

		tree, err := workspace.ScanTree(linkRoot)
		if err != nil {
			t.Fatalf("ScanTree(linkRoot): %v", err)
		}
		if tree.Name != "link_ws" || !containsFile(tree, "main.s") || !containsFile(tree, "a.s") || !containsFile(tree, "abs_via_link.s") {
			t.Errorf("ScanTree(linkRoot) missing expected entries: %+v", tree)
		}

		// Non-existent root directory should still allow valid relative paths and reject traversal.
		missingRoot := filepath.Join(parent, "does-not-exist-yet")
		evalParent, err := filepath.EvalSymlinks(parent)
		if err != nil {
			t.Fatalf("eval parent: %v", err)
		}
		gotAbs, gotRel, err = workspace.SafeJoin(missingRoot, "src/main.s")
		if err != nil {
			t.Fatalf("SafeJoin(missingRoot, src/main.s): %v", err)
		}
		wantMissingAbs := filepath.Join(evalParent, "does-not-exist-yet", "src", "main.s")
		if gotAbs != wantMissingAbs || gotRel != "src/main.s" {
			t.Errorf("SafeJoin(missingRoot, src/main.s) = (%q, %q), want (%q, %q)",
				gotAbs, gotRel, wantMissingAbs, "src/main.s")
		}
		if _, _, err := workspace.SafeJoin(missingRoot, "../escape.s"); !errors.Is(err, workspace.ErrPathOutsideRoot) {
			t.Errorf("SafeJoin(missingRoot, ../escape.s) err = %v, want ErrPathOutsideRoot", err)
		}
	})
}

func TestProjectConfigLoadSaveRoundTrip(t *testing.T) {
	t.Run("missing file returns empty config without error or warnings", func(t *testing.T) {
		root := t.TempDir()
		cfg, warnings, err := workspace.LoadProjectConfig(root)
		if err != nil {
			t.Fatalf("LoadProjectConfig missing file error: %v", err)
		}
		if len(warnings) != 0 {
			t.Errorf("warnings = %v, want none", warnings)
		}
		if cfg.Assembler != "" || cfg.EntryFile != "" || cfg.LinkLibc || len(cfg.IncludePaths) != 0 || len(cfg.Args) != 0 {
			t.Errorf("unexpected non-zero config: %+v", cfg)
		}
	})

	t.Run("malformed JSON returns warning without error", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, workspace.ProjectFileName), []byte("{bad json"), 0o644); err != nil {
			t.Fatalf("write malformed config: %v", err)
		}
		cfg, warnings, err := workspace.LoadProjectConfig(root)
		if err != nil {
			t.Fatalf("LoadProjectConfig malformed JSON returned error %v, want nil", err)
		}
		if len(warnings) == 0 {
			t.Fatalf("expected non-empty warnings for malformed JSON")
		}
		if cfg.Assembler != "" || cfg.EntryFile != "" {
			t.Errorf("expected zero config on malformed JSON, got %+v", cfg)
		}
	})

	t.Run("valid save and load round-trip with deterministic indented JSON", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
			t.Fatalf("mkdir src: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, "inc"), 0o755); err != nil {
			t.Fatalf("mkdir inc: %v", err)
		}

		want := workspace.ProjectConfig{
			Assembler:      "NASM",
			EntryFile:      "./src/main.asm",
			IncludePaths:   []string{".", "inc", "./inc", " "},
			Args:           []string{"--flag", "", "value"},
			ExtraAsmFlags:  []string{"-DDEBUG=1", "", "  "},
			ExtraLinkFlags: []string{"-z", "noexecstack", ""},
			LinkLibc:       true,
		}

		if err := workspace.SaveProjectConfig(root, want); err != nil {
			t.Fatalf("SaveProjectConfig: %v", err)
		}

		raw, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
		if err != nil {
			t.Fatalf("read saved .asmide.json: %v", err)
		}
		text := string(raw)
		if !strings.HasSuffix(text, "\n") {
			t.Errorf("saved JSON missing trailing newline")
		}
		if !strings.Contains(text, "\n  \"assembler\": \"nasm\"") {
			t.Errorf("saved JSON not indented or assembler not normalized:\n%s", text)
		}

		got, warnings, err := workspace.LoadProjectConfig(root)
		if err != nil {
			t.Fatalf("LoadProjectConfig: %v", err)
		}
		if len(warnings) != 0 {
			t.Errorf("unexpected warnings: %v", warnings)
		}
		if got.Assembler != "nasm" {
			t.Errorf("Assembler = %q, want %q", got.Assembler, "nasm")
		}
		if got.EntryFile != "src/main.asm" {
			t.Errorf("EntryFile = %q, want %q", got.EntryFile, "src/main.asm")
		}
		if !slices.Equal(got.IncludePaths, []string{".", "inc"}) {
			t.Errorf("IncludePaths = %v, want [. inc]", got.IncludePaths)
		}
		if !slices.Equal(got.Args, []string{"--flag", "", "value"}) {
			t.Errorf("Args = %v, want [--flag \"\" value]", got.Args)
		}
		if !slices.Equal(got.ExtraAsmFlags, []string{"-DDEBUG=1"}) {
			t.Errorf("ExtraAsmFlags = %v, want [-DDEBUG=1]", got.ExtraAsmFlags)
		}
		if !slices.Equal(got.ExtraLinkFlags, []string{"-z", "noexecstack"}) {
			t.Errorf("ExtraLinkFlags = %v, want [-z noexecstack]", got.ExtraLinkFlags)
		}
		if !got.LinkLibc {
			t.Errorf("LinkLibc = false, want true")
		}

		// Verify Clone creates independent slices.
		cloned := got.Clone()
		cloned.IncludePaths[0] = "mutated"
		cloned.Args[0] = "mutated"
		cloned.ExtraAsmFlags[0] = "mutated"
		cloned.ExtraLinkFlags[0] = "mutated"
		if got.IncludePaths[0] != "." || got.Args[0] != "--flag" || got.ExtraAsmFlags[0] != "-DDEBUG=1" || got.ExtraLinkFlags[0] != "-z" {
			t.Errorf("Clone did not deep-copy slices: %+v", got)
		}
	})

	t.Run("link_libc false is omitted via omitzero", func(t *testing.T) {
		root := t.TempDir()
		if err := workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "gas", LinkLibc: false}); err != nil {
			t.Fatalf("SaveProjectConfig: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(root, workspace.ProjectFileName))
		if err != nil {
			t.Fatalf("read saved .asmide.json: %v", err)
		}
		if strings.Contains(string(raw), "link_libc") {
			t.Errorf("expected link_libc=false to be omitted, got:\n%s", string(raw))
		}
	})

	t.Run("invalid assembler and escaping paths produce warnings and are sanitized", func(t *testing.T) {
		root := t.TempDir()
		rawJSON := `{
  "assembler": "fasm",
  "entry_file": "../outside.s",
  "include_paths": [".", "../escape", "/etc", "inc", "inc"]
}`
		if err := os.WriteFile(filepath.Join(root, workspace.ProjectFileName), []byte(rawJSON), 0o644); err != nil {
			t.Fatalf("write .asmide.json: %v", err)
		}

		cfg, warnings, err := workspace.LoadProjectConfig(root)
		if err != nil {
			t.Fatalf("LoadProjectConfig: %v", err)
		}
		if cfg.Assembler != "" {
			t.Errorf("Assembler = %q, want empty", cfg.Assembler)
		}
		if cfg.EntryFile != "" {
			t.Errorf("EntryFile = %q, want empty", cfg.EntryFile)
		}
		if !slices.Equal(cfg.IncludePaths, []string{".", "inc"}) {
			t.Errorf("IncludePaths = %v, want [. inc]", cfg.IncludePaths)
		}
		if len(warnings) < 4 {
			t.Errorf("expected at least 4 warnings (assembler, entry_file, 2 bad includes), got %d: %v", len(warnings), warnings)
		}
	})

	t.Run("normalize with empty root still rejects escaping paths", func(t *testing.T) {
		cfg, warnings := workspace.NormalizeProjectConfig("", workspace.ProjectConfig{
			Assembler:    "GAS",
			EntryFile:    "../bad.s",
			IncludePaths: []string{".", "inc", "/abs", "../up"},
		})
		if cfg.Assembler != "gas" {
			t.Errorf("Assembler = %q, want gas", cfg.Assembler)
		}
		if cfg.EntryFile != "" {
			t.Errorf("EntryFile = %q, want empty", cfg.EntryFile)
		}
		if !slices.Equal(cfg.IncludePaths, []string{".", "inc"}) {
			t.Errorf("IncludePaths = %v, want [. inc]", cfg.IncludePaths)
		}
		if len(warnings) < 3 {
			t.Errorf("expected at least 3 warnings, got %v", warnings)
		}
	})

	t.Run("oversized .asmide.json is rejected with ErrFileTooLarge", func(t *testing.T) {
		root := t.TempDir()
		oversized := make([]byte, (1<<20)+16)
		for i := range oversized {
			oversized[i] = ' '
		}
		if err := os.WriteFile(filepath.Join(root, workspace.ProjectFileName), oversized, 0o644); err != nil {
			t.Fatalf("write oversized config: %v", err)
		}

		_, _, err := workspace.LoadProjectConfig(root)
		if !errors.Is(err, workspace.ErrFileTooLarge) {
			t.Fatalf("LoadProjectConfig oversized err = %v, want ErrFileTooLarge", err)
		}
	})

	t.Run("save preserves existing regular file permissions and defaults to 0644", func(t *testing.T) {
		root := t.TempDir()
		cfgPath := filepath.Join(root, workspace.ProjectFileName)

		if err := workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "gas"}); err != nil {
			t.Fatalf("SaveProjectConfig initial: %v", err)
		}
		st, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat initial .asmide.json: %v", err)
		}
		if st.Mode().Perm() != 0o644 {
			t.Errorf("initial mode = %o, want 0644", st.Mode().Perm())
		}

		if err := os.Chmod(cfgPath, 0o600); err != nil {
			t.Fatalf("chmod 0600: %v", err)
		}
		if err := workspace.SaveProjectConfig(root, workspace.ProjectConfig{Assembler: "nasm"}); err != nil {
			t.Fatalf("SaveProjectConfig overwrite: %v", err)
		}
		st, err = os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat overwritten .asmide.json: %v", err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("overwritten mode = %o, want 0600", st.Mode().Perm())
		}
	})

	t.Run("escaping symlink or directory .asmide.json is rejected", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		outsideCfg := filepath.Join(outside, "external.json")
		if err := os.WriteFile(outsideCfg, []byte(`{"assembler":"gas"}`), 0o644); err != nil {
			t.Fatalf("write outsideCfg: %v", err)
		}
		if err := os.Symlink(outsideCfg, filepath.Join(root, workspace.ProjectFileName)); err != nil {
			t.Fatalf("symlink .asmide.json: %v", err)
		}
		if _, _, err := workspace.LoadProjectConfig(root); err == nil {
			t.Errorf("LoadProjectConfig accepted escaping symlink .asmide.json, want error")
		}

		dirRoot := t.TempDir()
		if err := os.Mkdir(filepath.Join(dirRoot, workspace.ProjectFileName), 0o755); err != nil {
			t.Fatalf("mkdir .asmide.json: %v", err)
		}
		if _, _, err := workspace.LoadProjectConfig(dirRoot); err == nil {
			t.Errorf("LoadProjectConfig accepted directory .asmide.json, want error")
		}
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
		if got := workspace.IsAssemblyFile(tc.name); got != tc.want {
			t.Errorf("IsAssemblyFile(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestScanTreeOrderingFiltersAndBounds(t *testing.T) {
	t.Run("ordering filters symlinks and clone independence", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()

		// Ignored directories should not appear.
		for _, ignored := range []string{".git", ".hg", ".svn", "node_modules", ".cache", "target", "dist", "__pycache__"} {
			dir := filepath.Join(root, ignored)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", ignored, err)
			}
			if err := os.WriteFile(filepath.Join(dir, "ignored.s"), []byte(""), 0o644); err != nil {
				t.Fatalf("write ignored file: %v", err)
			}
		}

		// Regular subdirectories and files to verify dirs-first & case-insensitive sort.
		for _, dir := range []string{"zeta", "Alpha", "beta"} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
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
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", rel, err)
			}
		}

		// Outside files & dirs for symlink safety tests.
		outsideFile := filepath.Join(outside, "secret.s")
		if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
			t.Fatalf("write outsideFile: %v", err)
		}
		if err := os.Symlink(outsideFile, filepath.Join(root, "escape_file.s")); err != nil {
			t.Fatalf("symlink escape_file.s: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "escape_dir")); err != nil {
			t.Fatalf("symlink escape_dir: %v", err)
		}
		if err := os.Symlink(filepath.Join(outside, "missing.s"), filepath.Join(root, "broken_escape.s")); err != nil {
			t.Fatalf("symlink broken_escape.s: %v", err)
		}
		// Symlinked directory pointing inside root (cycle/alias) must NOT be descended into.
		if err := os.Symlink(filepath.Join(root, "Alpha"), filepath.Join(root, "beta", "link_to_alpha")); err != nil {
			t.Fatalf("symlink link_to_alpha: %v", err)
		}
		// Symlinked file pointing inside root is safe to include.
		if err := os.Symlink(filepath.Join(root, "main.s"), filepath.Join(root, "link_main.s")); err != nil {
			t.Fatalf("symlink link_main.s: %v", err)
		}

		tree, err := workspace.ScanTree(root)
		if err != nil {
			t.Fatalf("ScanTree: %v", err)
		}
		if tree.Name != filepath.Base(root) {
			t.Errorf("root Name = %q, want %q", tree.Name, filepath.Base(root))
		}
		if tree.RelPath != "" {
			t.Errorf("root RelPath = %q, want empty", tree.RelPath)
		}
		if !tree.IsDir {
			t.Errorf("root IsDir = false, want true")
		}

		gotTopNames := make([]string, len(tree.Children))
		for i, c := range tree.Children {
			gotTopNames[i] = c.Name
		}
		wantTopNames := []string{"Alpha", "beta", "zeta", "alpha.asm", "link_main.s", "main.s", "README.md"}
		if !slices.Equal(gotTopNames, wantTopNames) {
			t.Fatalf("top-level children = %v, want %v", gotTopNames, wantTopNames)
		}

		// Verify Alpha children, RelPath forward slashes, and IsAsm flags.
		alphaNode := tree.Children[0]
		if !alphaNode.IsDir || alphaNode.RelPath != "Alpha" {
			t.Fatalf("Alpha node = %+v, want dir with RelPath Alpha", alphaNode)
		}
		if len(alphaNode.Children) != 2 {
			t.Fatalf("Alpha children count = %d, want 2", len(alphaNode.Children))
		}
		if alphaNode.Children[0].RelPath != "Alpha/entry.S" || !alphaNode.Children[0].IsAsm {
			t.Errorf("Alpha child 0 = %+v, want Alpha/entry.S IsAsm=true", alphaNode.Children[0])
		}
		if alphaNode.Children[1].RelPath != "Alpha/macros.INC" || !alphaNode.Children[1].IsAsm {
			t.Errorf("Alpha child 1 = %+v, want Alpha/macros.INC IsAsm=true", alphaNode.Children[1])
		}

		// Verify beta/link_to_alpha was NOT descended into.
		betaNode := tree.Children[1]
		for _, child := range betaNode.Children {
			if child.Name == "link_to_alpha" && len(child.Children) > 0 {
				t.Errorf("symlinked directory link_to_alpha was descended into: %+v", child.Children)
			}
			if child.Name == "helper.c" && child.IsAsm {
				t.Errorf("helper.c should have IsAsm=false")
			}
		}

		// Verify README.md IsAsm == false.
		readmeNode := tree.Children[len(tree.Children)-1]
		if readmeNode.Name != "README.md" || readmeNode.IsAsm {
			t.Errorf("README.md node = %+v, want IsAsm=false", readmeNode)
		}

		// Verify Clone is nil-safe and deeply independent.
		var nilNode *workspace.FileNode
		if nilNode.Clone() != nil {
			t.Errorf("nil.Clone() != nil")
		}
		cloned := tree.Clone()
		cloned.Children[0].Name = "mutated"
		cloned.Children[0].Children[0].Name = "mutated_child"
		if tree.Children[0].Name != "Alpha" || tree.Children[0].Children[0].Name != "entry.S" {
			t.Errorf("Clone did not deep-copy tree")
		}
	})

	t.Run("max depth bound prevents deep descent", func(t *testing.T) {
		root := t.TempDir()
		cur := root
		for i := range 16 {
			cur = filepath.Join(cur, fmt.Sprintf("d%02d", i))
			if err := os.MkdirAll(cur, 0o755); err != nil {
				t.Fatalf("mkdir depth %d: %v", i, err)
			}
		}
		if err := os.WriteFile(filepath.Join(cur, "too_deep.s"), []byte(""), 0o644); err != nil {
			t.Fatalf("write too_deep.s: %v", err)
		}

		tree, err := workspace.ScanTree(root)
		if err != nil {
			t.Fatalf("ScanTree: %v", err)
		}
		maxDepth := measureDepth(tree)
		if maxDepth > 12 {
			t.Errorf("scanned depth = %d, want <= 12", maxDepth)
		}
		if containsFile(tree, "too_deep.s") {
			t.Errorf("file beyond max depth was scanned")
		}
	})

	t.Run("max entries bound caps total nodes", func(t *testing.T) {
		root := t.TempDir()
		for i := range 2050 {
			name := fmt.Sprintf("f%04d.s", i)
			if err := os.WriteFile(filepath.Join(root, name), nil, 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}

		tree, err := workspace.ScanTree(root)
		if err != nil {
			t.Fatalf("ScanTree: %v", err)
		}
		total := countNodes(tree) - 1 // exclude root
		if total > 2000 {
			t.Errorf("scanned entries = %d, want <= 2000", total)
		}
		if total != 2000 {
			t.Errorf("scanned entries = %d, want 2000", total)
		}
	})

	t.Run("non-existent or file-as-root returns error", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if _, err := workspace.ScanTree(missing); err == nil {
			t.Errorf("ScanTree(%q) succeeded, want error", missing)
		}

		fileRoot := filepath.Join(t.TempDir(), "file.s")
		if err := os.WriteFile(fileRoot, []byte(""), 0o644); err != nil {
			t.Fatalf("write fileRoot: %v", err)
		}
		if _, err := workspace.ScanTree(fileRoot); err == nil {
			t.Errorf("ScanTree(file) succeeded, want error")
		}

		if _, err := workspace.ScanTree(""); err == nil {
			t.Errorf("ScanTree(\"\") succeeded, want error")
		}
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
	if err := workspace.SaveProjectConfig(root, workspace.ProjectConfig{TestsDir: "cases"}); err != nil {
		t.Fatal(err)
	}
	got, warnings, err := workspace.LoadProjectConfig(root)
	if err != nil || len(warnings) != 0 || got.TestsDir != "cases" {
		t.Fatalf("got %+v, %v, %v", got, warnings, err)
	}
	if got, warnings := workspace.NormalizeProjectConfig(root, workspace.ProjectConfig{TestsDir: "./"}); got.TestsDir != "." || len(warnings) != 0 {
		t.Errorf("root: %q, %v", got.TestsDir, warnings)
	}
	for _, bad := range []string{"../x", "/etc"} {
		got, warnings := workspace.NormalizeProjectConfig(root, workspace.ProjectConfig{TestsDir: bad})
		if got.TestsDir != "" || len(warnings) != 1 || !strings.Contains(warnings[0], "tests_dir") {
			t.Errorf("%q: %q, %v", bad, got.TestsDir, warnings)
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
		if got.Assembler != tt.want || (len(warnings) > 0) != tt.warns {
			t.Errorf("assembler %q: got %q, warnings %q, want %q, warning %v", tt.in, got.Assembler, warnings, tt.want, tt.warns)
		}
	}
}
