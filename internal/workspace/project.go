// Package workspace manages folder workspaces, .ayra.json project
// configuration, path-traversal guards, bounded directory tree scanning,
// creating, moving, duplicating and deleting files and folders, multi-tab editor
// documents, and session persistence.
//
// It intentionally contains zero UI or rendering imports so workspace logic
// remains pure Go and unit-testable without a display server.
package workspace

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// ProjectFileName is the workspace-local JSON configuration filename.
	ProjectFileName = ".ayra.json"

	maxProjectConfigBytes = 1 << 20 // 1 MiB cap for .ayra.json files
	maxSymlinkHops        = 40
)

// Values of ProjectConfig.Machine: what the program is when it runs directly on
// the machine instead of on Linux.
const (
	MachineBootSector = "boot-sector" // the BIOS loads it from a disk
	MachineKernel     = "kernel"      // the emulator loads the ELF file by its PVH note
)

var (
	// ErrPathOutsideRoot reports that a relative path or symlink escapes the
	// workspace root directory.
	ErrPathOutsideRoot = errors.New("path escapes workspace root")

	// ErrFileTooLarge reports that a workspace file exceeds the configured safety limit.
	ErrFileTooLarge = errors.New("file exceeds size limit")
)

// ProjectConfig holds per-workspace toolchain and execution overrides persisted
// in .ayra.json at the workspace root.
type ProjectConfig struct {
	Assembler      string   `json:"assembler,omitempty"`
	EntryFile      string   `json:"entry_file,omitempty"`
	IncludePaths   []string `json:"include_paths,omitempty"`
	Args           []string `json:"args,omitempty"`
	ExtraAsmFlags  []string `json:"extra_asm_flags,omitempty"`
	ExtraLinkFlags []string `json:"extra_link_flags,omitempty"`
	LinkLibc       bool     `json:"link_libc,omitzero"`
	TestsDir       string   `json:"tests_dir,omitempty"` // testcase directory; "tests" when empty
	// Machine is MachineBootSector, MachineKernel or "" for a Linux program.
	Machine string `json:"machine,omitempty"`
	// DisableAI turns AI Explain off for this project. There is no field to
	// turn it on: a project file is untrusted. LoadProjectConfig also sets it for
	// a misspelled key.
	DisableAI bool `json:"disable_ai,omitzero"`
	// Unreadable reports that the file exists but LoadProjectConfig could not
	// use it. DisableAI is then set, because the file may have asked for that.
	Unreadable bool `json:"-"`
}

// Clone returns a deep copy of p so callers can modify slice fields without
// mutating shared workspace snapshots.
func (p ProjectConfig) Clone() ProjectConfig {
	out := p
	out.IncludePaths = slices.Clone(p.IncludePaths)
	out.Args = slices.Clone(p.Args)
	out.ExtraAsmFlags = slices.Clone(p.ExtraAsmFlags)
	out.ExtraLinkFlags = slices.Clone(p.ExtraLinkFlags)
	return out
}

// SafeJoin joins rel onto root while preventing lexical and symlink-based
// traversal outside root.
//
// It rejects empty roots, empty/whitespace relative paths, NUL bytes, absolute
// or rooted paths, paths cleaning to "." or escaping via "..", and any existing
// or broken symlink component whose target resolves outside root.
//
// On success, SafeJoin returns filepath.Join(evalRoot, cleanRel) (with
// workspace root symlinks resolved and the relative path preserved and verified
// to remain strictly inside root) along with the cleaned forward-slash relative
// path.
func SafeJoin(root, rel string) (absPath, cleanRel string, err error) {
	if strings.TrimSpace(root) == "" || strings.ContainsRune(root, 0) {
		return "", "", fmt.Errorf("%w: invalid workspace root", ErrPathOutsideRoot)
	}
	if err := validateRawRelative(rel); err != nil {
		return "", "", err
	}

	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace root: %w", err)
	}

	joined := filepath.Join(absRoot, rel)
	relCheck, err := filepath.Rel(absRoot, joined)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrPathOutsideRoot, err)
	}
	if relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: %q", ErrPathOutsideRoot, rel)
	}

	evalRoot, err := evalSymlinksDeepest(absRoot)
	if err != nil {
		return "", "", fmt.Errorf("resolve workspace root symlinks: %w", err)
	}

	if err := verifyPathWithinRoot(absRoot, evalRoot, rel); err != nil {
		return "", "", err
	}

	return filepath.Join(evalRoot, relCheck), filepath.ToSlash(relCheck), nil
}

// NormalizeProjectConfig validates and normalizes cfg relative to root.
//
// Unsupported assembler and machine names, escaping entry files, and escaping or absolute
// include paths are dropped with human-readable warnings rather than failing.
// TestsDir and IncludePaths permit "." for the workspace root, and IncludePaths
// is deduplicated in order. ExtraAsmFlags and ExtraLinkFlags drop blank elements while Args is
// preserved verbatim because empty arguments can be intentional. LinkLibc is
// turned off for a machine, which has no libc to call.
func NormalizeProjectConfig(root string, cfg ProjectConfig) (ProjectConfig, []string) {
	out := cfg.Clone()
	var warnings []string
	hasRoot := strings.TrimSpace(root) != ""

	asm := strings.ToLower(strings.TrimSpace(out.Assembler))
	if asm != "" && asm != "gas" && asm != "nasm" && asm != "clang" {
		warnings = append(warnings, fmt.Sprintf("unsupported assembler %q in %s; ignoring", out.Assembler, ProjectFileName))
		asm = ""
	}
	out.Assembler = asm

	out.Machine = strings.ToLower(strings.TrimSpace(out.Machine))
	switch out.Machine {
	case "":
	case MachineBootSector, MachineKernel:
		if out.LinkLibc {
			warnings = append(warnings, fmt.Sprintf("link_libc in %s does not work with machine %q; ignoring link_libc", ProjectFileName, out.Machine))
			out.LinkLibc = false
		}
	default:
		warnings = append(warnings, fmt.Sprintf("unsupported machine %q in %s; ignoring", cfg.Machine, ProjectFileName))
		out.Machine = ""
	}

	entry := strings.TrimSpace(out.EntryFile)
	if entry != "" {
		cleanEntry, err := normalizeRelativePath(root, hasRoot, entry)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid entry_file %q in %s: %v", out.EntryFile, ProjectFileName, err))
			entry = ""
		} else {
			entry = cleanEntry
		}
	}
	out.EntryFile = entry

	tests := strings.TrimSpace(out.TestsDir)
	if tests != "" {
		cleanTests, err := normalizeRelativeDir(root, hasRoot, tests)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid tests_dir %q in %s: %v", out.TestsDir, ProjectFileName, err))
			tests = ""
		} else {
			tests = cleanTests
		}
	}
	out.TestsDir = tests

	var cleanIncludes []string
	for _, raw := range out.IncludePaths {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		norm, err := normalizeRelativeDir(root, hasRoot, trimmed)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("invalid include_path %q in %s: %v", raw, ProjectFileName, err))
			continue
		}

		if !slices.Contains(cleanIncludes, norm) {
			cleanIncludes = append(cleanIncludes, norm)
		}
	}
	out.IncludePaths = cleanIncludes

	if len(out.Args) == 0 {
		out.Args = nil
	}
	out.ExtraAsmFlags = compactNonBlank(out.ExtraAsmFlags)
	out.ExtraLinkFlags = compactNonBlank(out.ExtraLinkFlags)

	return out, warnings
}

// LoadProjectConfig reads and normalizes .ayra.json from root using an
// os.Root handle so symlinks cannot escape the workspace root.
//
// A missing .ayra.json returns a zero ProjectConfig with no warnings or error.
// Malformed JSON returns a warning and nil error so opening a workspace folder
// is never blocked. Oversized files fail with ErrFileTooLarge, and other I/O
// errors are returned wrapped. In all these cases the ProjectConfig has only
// DisableAI and Unreadable set, so that a typo cannot turn AI Explain back on.
//
// An unknown key returns a warning. One that differs from disable_ai only in
// case, "_" and "-" also sets DisableAI, unless its value is false.
func LoadProjectConfig(root string) (ProjectConfig, []string, error) {
	unreadable := ProjectConfig{DisableAI: true, Unreadable: true}
	if strings.TrimSpace(root) == "" {
		return unreadable, nil, fmt.Errorf("empty workspace root")
	}

	dirRoot, err := os.OpenRoot(filepath.Clean(root))
	if err != nil {
		return unreadable, nil, fmt.Errorf("open workspace root %q: %w", root, err)
	}
	defer func() { _ = dirRoot.Close() }()

	// Stat via os.Root before Open so escaping symlinks and special files (such
	// as FIFOs or directories) are rejected without blocking on Open.
	preInfo, err := dirRoot.Stat(ProjectFileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}, nil, nil
		}
		return unreadable, nil, fmt.Errorf("stat %s: %w", ProjectFileName, err)
	}
	if !preInfo.Mode().IsRegular() {
		return unreadable, nil, fmt.Errorf("%s is not a regular file", ProjectFileName)
	}

	f, err := dirRoot.Open(ProjectFileName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ProjectConfig{}, nil, nil
		}
		return unreadable, nil, fmt.Errorf("open %s: %w", ProjectFileName, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return unreadable, nil, fmt.Errorf("stat %s: %w", ProjectFileName, err)
	}
	if !info.Mode().IsRegular() {
		return unreadable, nil, fmt.Errorf("%s is not a regular file", ProjectFileName)
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxProjectConfigBytes+1))
	if err != nil {
		return unreadable, nil, fmt.Errorf("read %s: %w", ProjectFileName, err)
	}
	if len(raw) > maxProjectConfigBytes {
		return unreadable, nil, fmt.Errorf("%s exceeds %d bytes: %w", ProjectFileName, maxProjectConfigBytes, ErrFileTooLarge)
	}

	var file struct {
		ProjectConfig
		Unknown map[string]jsontext.Value `json:",embed"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		warn := fmt.Sprintf("failed to parse %s (%v); ignoring project config", ProjectFileName, err)
		return unreadable, []string{warn}, nil
	}

	cfg, warnings := NormalizeProjectConfig(root, file.ProjectConfig)
	for _, key := range slices.Sorted(maps.Keys(file.Unknown)) {
		warn := fmt.Sprintf("unknown key %q in %s; ignoring", key, ProjectFileName)
		if isMisspelledDisableAI(key) && string(file.Unknown[key]) != "false" && !cfg.DisableAI {
			cfg.DisableAI = true
			warn = fmt.Sprintf("unknown key %q in %s; turning AI Explain off, as disable_ai does", key, ProjectFileName)
		}
		warnings = append(warnings, warn)
	}
	return cfg, warnings, nil
}

// isMisspelledDisableAI reports whether an unknown key was meant as disable_ai.
func isMisspelledDisableAI(key string) bool {
	return strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key)) == "disableai"
}

// SaveProjectConfig normalizes cfg and writes .ayra.json atomically into root
// using deterministic, indented JSON terminated with a trailing newline.
func SaveProjectConfig(root string, cfg ProjectConfig) error {
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("empty workspace root")
	}
	cleanRoot := filepath.Clean(root)
	info, err := os.Stat(cleanRoot)
	if err != nil {
		return fmt.Errorf("stat workspace root %q: %w", cleanRoot, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace root %q is not a directory", cleanRoot)
	}

	norm, _ := NormalizeProjectConfig(cleanRoot, cfg)
	data, err := json.Marshal(&norm, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("marshal %s: %w", ProjectFileName, err)
	}
	data = append(data, '\n')

	return atomicWriteFile(filepath.Join(cleanRoot, ProjectFileName), data)
}

// RetargetProjectPaths follows the rename of oldRel to newRel in .ayra.json:
// entry_file, tests_dir and include_paths values that name oldRel, or something
// inside it, get the new path. It returns the keys concerned, also with an
// error; without write it only reports them.
//
// Only those values change. SaveProjectConfig would drop the user's formatting,
// unknown keys and invalid values.
func RetargetProjectPaths(root, oldRel, newRel string, write bool) ([]string, error) {
	file := filepath.Join(root, ProjectFileName)
	st, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", ProjectFileName, err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", ProjectFileName)
	}
	if st.Size() > maxProjectConfigBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes: %w", ProjectFileName, maxProjectConfigBytes, ErrFileTooLarge)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ProjectFileName, err)
	}
	out, keys, err := retargetJSONPaths(raw, oldRel, newRel)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", ProjectFileName, err)
	}
	if len(keys) == 0 || !write {
		return keys, nil
	}
	return keys, atomicWriteFile(file, out)
}

func retargetJSONPaths(raw []byte, oldRel, newRel string) (out []byte, keys []string, err error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, nil, errors.New("invalid JSON")
	}
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	if dec.PeekKind() != '{' {
		return raw, nil, nil
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, nil, err
	}
	copied := 0 // bytes of raw already in out
	// retarget reads the next value and replaces it if it is a path that moved.
	retarget := func(key string) error {
		val, err := dec.ReadValue()
		if err != nil || val.Kind() != '"' {
			return err
		}
		end := int(dec.InputOffset())
		start := end - len(val)
		var old string
		if err := json.Unmarshal(val, &old); err != nil {
			return err
		}
		clean := path.Clean(strings.TrimSpace(old))
		if !IsAtOrUnder(clean, oldRel) {
			return nil
		}
		repl, err := json.Marshal(newRel + strings.TrimPrefix(clean, oldRel))
		if err != nil {
			return err
		}
		out = append(append(out, raw[copied:start]...), repl...)
		copied = end
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		return nil
	}
	for dec.PeekKind() != '}' {
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, nil, err
		}
		key := tok.String()
		switch {
		case key == "entry_file" || key == "tests_dir":
			err = retarget(key)
		case key == "include_paths" && dec.PeekKind() == '[':
			if _, err = dec.ReadToken(); err != nil {
				return nil, nil, err
			}
			for err == nil && dec.PeekKind() != ']' {
				err = retarget(key)
			}
			if err == nil {
				_, err = dec.ReadToken()
			}
		default:
			err = dec.SkipValue()
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return append(out, raw[copied:]...), keys, nil
}

func isAbsoluteOrRooted(p string) bool {
	return filepath.IsAbs(p) ||
		strings.HasPrefix(p, "/") ||
		strings.HasPrefix(p, "\\") ||
		filepath.VolumeName(p) != ""
}

func validateRawRelative(rel string) error {
	if strings.TrimSpace(rel) == "" {
		return fmt.Errorf("%w: empty relative path", ErrPathOutsideRoot)
	}
	if strings.ContainsRune(rel, 0) {
		return fmt.Errorf("%w: path contains NUL byte", ErrPathOutsideRoot)
	}
	if isAbsoluteOrRooted(rel) {
		return fmt.Errorf("%w: absolute path %q", ErrPathOutsideRoot, rel)
	}
	return nil
}

func normalizeRelativeDir(root string, hasRoot bool, rel string) (string, error) {
	if err := validateRawRelative(rel); err != nil {
		return "", err
	}
	if filepath.Clean(rel) == "." {
		return ".", nil
	}
	return normalizeRelativePath(root, hasRoot, rel)
}

func normalizeRelativePath(root string, hasRoot bool, rel string) (string, error) {
	if hasRoot {
		_, cleanRel, err := SafeJoin(root, rel)
		return cleanRel, err
	}
	if err := validateRawRelative(rel); err != nil {
		return "", err
	}
	cleaned := filepath.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrPathOutsideRoot, rel)
	}
	return filepath.ToSlash(cleaned), nil
}

func compactNonBlank(in []string) []string {
	var out []string
	for _, s := range in {
		if strings.TrimSpace(s) == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func evalSymlinksDeepest(path string) (string, error) {
	clean := filepath.Clean(path)
	var tail []string
	cur := clean
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			slices.Reverse(tail)
			return filepath.Join(append([]string{resolved}, tail...)...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func splitRawPathSegments(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
}

func stripRootPrefix(root, target string) (string, bool) {
	if target == root {
		return "", true
	}
	if !strings.HasPrefix(target, root) {
		return "", false
	}
	if strings.HasSuffix(root, "/") || strings.HasSuffix(root, string(filepath.Separator)) {
		return target[len(root):], true
	}
	rest := target[len(root):]
	if rest[0] == '/' || rest[0] == byte(filepath.Separator) {
		return rest[1:], true
	}
	return "", false
}

func verifyPathWithinRoot(absRoot, evalRoot, rawRel string) error {
	queue := splitRawPathSegments(rawRel)
	cur := evalRoot
	hops := 0

	for len(queue) > 0 {
		seg := queue[0]
		queue = queue[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if cur == evalRoot {
				return fmt.Errorf("%w: %q", ErrPathOutsideRoot, rawRel)
			}
			cur = filepath.Dir(cur)
			if !isWithinRoot(evalRoot, cur) {
				return fmt.Errorf("%w: %q", ErrPathOutsideRoot, rawRel)
			}
			continue
		}

		candidate := filepath.Join(cur, seg)
		if !isWithinRoot(evalRoot, candidate) {
			return fmt.Errorf("%w: %q", ErrPathOutsideRoot, rawRel)
		}

		info, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Step into the non-existent segment and keep processing remaining
				// segments one by one so trailing ".." cannot bypass checks.
				cur = candidate
				continue
			}
			return fmt.Errorf("stat workspace path %q: %w", rawRel, err)
		}

		if info.Mode()&fs.ModeSymlink == 0 {
			cur = candidate
			continue
		}

		hops++
		if hops > maxSymlinkHops {
			return fmt.Errorf("%w: too many symlink hops in %q", ErrPathOutsideRoot, rawRel)
		}

		target, err := os.Readlink(candidate)
		if err != nil {
			return fmt.Errorf("readlink %q: %w", rawRel, err)
		}
		if strings.ContainsRune(target, 0) {
			return fmt.Errorf("%w: symlink %q contains NUL byte", ErrPathOutsideRoot, rawRel)
		}

		if isAbsoluteOrRooted(target) {
			rest, ok := stripRootPrefix(evalRoot, target)
			if !ok && absRoot != evalRoot {
				rest, ok = stripRootPrefix(absRoot, target)
			}
			if !ok {
				return fmt.Errorf("%w: symlink %q escapes workspace root", ErrPathOutsideRoot, rawRel)
			}
			cur = evalRoot
			if targetParts := splitRawPathSegments(rest); len(targetParts) > 0 {
				queue = append(targetParts, queue...)
			}
			continue
		}

		// Relative symlink: resolve raw segments from cur (parent directory of candidate)
		// without lexically collapsing "<symlink>/..".
		if targetParts := splitRawPathSegments(target); len(targetParts) > 0 {
			queue = append(targetParts, queue...)
		}
	}

	if !isWithinRoot(evalRoot, cur) || cur == evalRoot {
		return fmt.Errorf("%w: %q", ErrPathOutsideRoot, rawRel)
	}
	return nil
}

// RelInside returns path relative to root, a folder with its symlinks resolved.
// ok is false when path is outside root or its folder does not exist.
func RelInside(root, path string) (rel string, ok bool) {
	if root == "" {
		return "", false
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", false
	}
	rel, err = filepath.Rel(root, filepath.Join(dir, filepath.Base(path)))
	return rel, err == nil && rel != "." && filepath.IsLocal(rel)
}

// WriteFile writes content atomically to a path the user chose, which may be
// outside the workspace, and keeps the permissions of a file it replaces.
func WriteFile(path, content string) error {
	return atomicWriteFile(path, []byte(content))
}

func atomicWriteFile(path string, data []byte) error {
	return atomicWriteFileMode(path, data, 0o644, true)
}

// WriteFileAtomic writes data to path atomically via a temp file and rename.
func WriteFileAtomic(path string, data []byte, mode fs.FileMode) error {
	return atomicWriteFileMode(path, data, mode, false)
}

func atomicWriteFileMode(path string, data []byte, defaultMode fs.FileMode, preserveExisting bool) error {
	cleanPath := filepath.Clean(path)
	dir := filepath.Dir(cleanPath)

	mode := defaultMode
	if preserveExisting {
		if st, err := os.Lstat(cleanPath); err == nil && st.Mode().IsRegular() {
			mode = st.Mode().Perm()
		}
	}

	tmp, err := os.CreateTemp(dir, ".ayra-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, cleanPath); err != nil {
		return fmt.Errorf("replace %q: %w", cleanPath, err)
	}
	renamed = true
	return nil
}
