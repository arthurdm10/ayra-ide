package tutorial

import (
	"bytes"
	"debug/elf"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/workspace"
)

// Dir returns the on-disk workspace path for lesson l and syntax under lessonsDir.
func Dir(lessonsDir string, l Lesson, syntax string) string {
	return filepath.Join(lessonsDir, l.PackID, l.Dir, syntax)
}

// Match reports whether root is the exact lesson folder for one of lessons and
// returns the matching lesson and syntax variant. Symlinks in lessonsDir and
// root are resolved before comparison.
func Match(lessonsDir, root string, lessons []Lesson) (Lesson, string, bool) {
	if strings.TrimSpace(lessonsDir) == "" || strings.TrimSpace(root) == "" {
		return Lesson{}, "", false
	}
	resolvedBase := resolveCleanPath(lessonsDir)
	resolvedRoot := resolveCleanPath(root)
	rel, err := filepath.Rel(resolvedBase, resolvedRoot)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return Lesson{}, "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) != 3 {
		return Lesson{}, "", false
	}
	packID, dirName, syntax := parts[0], parts[1], parts[2]
	for _, l := range lessons {
		if l.PackID != packID || l.Dir != dirName {
			continue
		}
		for _, v := range l.Variants {
			if v.Syntax == syntax {
				return l, syntax, true
			}
		}
	}
	return Lesson{}, "", false
}

// Leftovers returns the lesson folders under lessonsDir that belong to none of
// lessons: those of a lesson, or an assembler variant of one, that was removed or
// renamed. They can hold the learner's work, so ask before touching them.
//
// Only a real <pack>/<lesson>/<syntax> folder with a project file counts, as
// Materialize writes it. Symlinks, hidden folders and anything else the user put
// there are left out. Without lessons it returns nothing, since then every folder
// would look abandoned.
func Leftovers(lessonsDir string, lessons []Lesson) ([]string, error) {
	if strings.TrimSpace(lessonsDir) == "" || len(lessons) == 0 {
		return nil, nil
	}
	known := make(map[string]bool)
	for _, l := range lessons {
		for _, v := range l.Variants {
			known[Dir(lessonsDir, l, v.Syntax)] = true
		}
	}
	dirs := []string{lessonsDir}
	for range 3 { // pack, lesson, syntax
		var next []string
		for _, dir := range dirs {
			entries, err := os.ReadDir(dir)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("list lesson folders: %w", err)
			}
			for _, e := range entries {
				if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
					next = append(next, filepath.Join(dir, e.Name()))
				}
			}
		}
		dirs = next
	}
	return slices.DeleteFunc(dirs, func(dir string) bool {
		syntax := filepath.Base(dir)
		info, err := os.Lstat(filepath.Join(dir, workspace.ProjectFileName))
		return known[dir] || syntax != "gas" && syntax != "nasm" || err != nil || !info.Mode().IsRegular()
	}), nil
}

func resolveCleanPath(p string) string {
	abs, err := filepath.Abs(filepath.Clean(p))
	if err != nil {
		abs = filepath.Clean(p)
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval)
	}
	return abs
}

// Materialize creates the lesson folder for (l, syntax) if it does not already
// exist, leaving any existing learner files untouched. Files are written to a
// sibling temporary directory and renamed into place so failures never leave
// a partial folder.
func Materialize(lessonsDir string, l Lesson, syntax string) (string, error) {
	v, ok := findVariant(l, syntax)
	if !ok {
		return "", fmt.Errorf("lesson %q has no %q variant", l.ID, syntax)
	}
	target := Dir(lessonsDir, l, syntax)
	if !isWithin(lessonsDir, target) {
		return "", fmt.Errorf("lesson path %q escapes lessons directory", target)
	}
	if info, err := os.Stat(target); err == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("lesson path %q exists and is not a directory", target)
		}
		return target, nil
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("create lesson parent dir: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".lesson-*")
	if err != nil {
		return "", fmt.Errorf("create temp lesson dir: %w", err)
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := writeVariantFiles(tmp, v); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		// If another caller materialized target concurrently, keep it.
		if info, statErr := os.Stat(target); statErr == nil && info.IsDir() {
			return target, nil
		}
		return "", fmt.Errorf("move lesson dir into place: %w", err)
	}
	cleanupTmp = false
	return target, nil
}

// Reset replaces the lesson folder for (l, syntax) with a fresh copy of its
// starter files, removing any extra files. The existing folder is preserved if
// writing the replacement fails.
func Reset(lessonsDir string, l Lesson, syntax string) (string, error) {
	v, ok := findVariant(l, syntax)
	if !ok {
		return "", fmt.Errorf("lesson %q has no %q variant", l.ID, syntax)
	}
	target := Dir(lessonsDir, l, syntax)
	if !isWithin(lessonsDir, target) {
		return "", fmt.Errorf("lesson path %q escapes lessons directory", target)
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("create lesson parent dir: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".lesson-*")
	if err != nil {
		return "", fmt.Errorf("create temp lesson dir: %w", err)
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := writeVariantFiles(tmp, v); err != nil {
		return "", err
	}

	var backup string
	if _, err := os.Stat(target); err == nil {
		backup, err = os.MkdirTemp(parent, ".lesson-old-*")
		if err != nil {
			return "", fmt.Errorf("create backup slot: %w", err)
		}
		_ = os.Remove(backup)
		if err := os.Rename(target, backup); err != nil {
			return "", fmt.Errorf("move old lesson aside: %w", err)
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target)
		}
		return "", fmt.Errorf("replace lesson dir: %w", err)
	}
	cleanupTmp = false
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return target, nil
}

func findVariant(l Lesson, syntax string) (Variant, bool) {
	for _, v := range l.Variants {
		if v.Syntax == syntax {
			return v, true
		}
	}
	return Variant{}, false
}

// writeVariantFiles writes v's starter files under dir. A program among them is
// made executable: embedded files have no mode, and the debugger refuses a file
// it may not run.
func writeVariantFiles(dir string, v Variant) error {
	for rel, data := range v.Files {
		if !isCleanRelative(rel) {
			return fmt.Errorf("invalid lesson file path %q", rel)
		}
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if !isWithin(dir, full) {
			return fmt.Errorf("lesson file path %q escapes destination", rel)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("create directory for %s: %w", rel, err)
		}
		mode := fs.FileMode(0o644)
		if bytes.HasPrefix(data, []byte(elf.ELFMAG)) {
			mode = 0o755
		}
		if err := workspace.WriteFileAtomic(full, data, mode); err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	return nil
}

func isWithin(base, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	return err == nil && rel != "." && filepath.IsLocal(rel)
}
