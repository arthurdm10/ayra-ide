package workspace

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	folderStatesDirName = "folders"
	maxFolderStateBytes = 1 << 20 // 1 MiB, as for session.json
	maxSavedBreakpoints = 1000    // in one folder
	maxFolderStates     = 200     // folders remembered
)

// FolderState is what the IDE remembers about one workspace folder while
// another is open, in a file of its own beside session.json. It never goes into
// .ayra.json: that file is shared, and the debugger runs the conditions.
type FolderState struct {
	// Folder is the folder's absolute path. LoadFolderState checks it, as the
	// name of the file is only a hash.
	Folder string `json:"folder"`
	// Breakpoints are the source breakpoints by slash-separated relative path.
	Breakpoints map[string][]SavedBreakpoint `json:"breakpoints,omitempty"`
	// Values are the watched values, in the order of the list.
	Values []SavedValue `json:"values,omitempty"`
}

// SavedValue is an expression whose value is shown at every stop. Type is one of
// the value types of internal/app; Count and Size are those of an array.
type SavedValue struct {
	Expr  string `json:"expr"`
	Type  string `json:"type"`
	Count int    `json:"count,omitzero"`
	Size  int    `json:"size,omitzero"` // bytes of one element
}

// SavedBreakpoint is a source breakpoint with the text of its line, by which it
// is found again after the file has changed.
type SavedBreakpoint struct {
	Line        int    `json:"line"` // 1-based
	Text        string `json:"text"`
	Disabled    bool   `json:"disabled,omitzero"`
	Condition   string `json:"condition,omitempty"`
	IgnoreCount int    `json:"ignore_count,omitzero"`
	LogMessage  string `json:"log_message,omitempty"`
}

// FolderStatePath returns the state file of the absolute path folder, in a
// directory beside the session file at sessionPath.
func FolderStatePath(sessionPath, folder string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(folder)))
	return filepath.Join(filepath.Dir(sessionPath), folderStatesDirName, hex.EncodeToString(sum[:])+".json")
}

// LoadFolderState reads the state of folder from path. A missing file gives a
// zero FolderState. A malformed or oversized file, or one of another folder, is
// an error, which must not keep the folder from opening. Unknown fields are
// ignored. The breakpoints and values are as the file has them: their paths, lines
// and expressions, and the number of values, are for the caller to check.
func LoadFolderState(path, folder string) (FolderState, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return FolderState{}, nil
	}
	if err != nil {
		return FolderState{}, fmt.Errorf("stat folder state: %w", err)
	}
	if !info.Mode().IsRegular() {
		return FolderState{}, fmt.Errorf("folder state %q is not a regular file", path)
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) { // another window has just removed it
		return FolderState{}, nil
	}
	if err != nil {
		return FolderState{}, fmt.Errorf("open folder state: %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxFolderStateBytes+1))
	if err != nil {
		return FolderState{}, fmt.Errorf("read folder state: %w", err)
	}
	if len(raw) > maxFolderStateBytes {
		return FolderState{}, fmt.Errorf("folder state %q exceeds %d bytes: %w", path, maxFolderStateBytes, ErrFileTooLarge)
	}

	var state FolderState
	if err := json.Unmarshal(raw, &state); err != nil {
		return FolderState{}, fmt.Errorf("parse folder state %q: %w", path, err)
	}
	if want := folderName(folder); state.Folder != want {
		return FolderState{}, fmt.Errorf("folder state %q is of %q, not of %q", path, state.Folder, want)
	}
	count := 0
	for _, bps := range state.Breakpoints {
		count += len(bps)
	}
	if count > maxSavedBreakpoints {
		return FolderState{}, fmt.Errorf("folder state %q has more than %d breakpoints", path, maxSavedBreakpoints)
	}
	for key, bps := range maps.Clone(state.Breakpoints) {
		if rel := pathOfKey(key); rel != key {
			delete(state.Breakpoints, key)
			state.Breakpoints[rel] = bps
		}
	}
	return state, nil
}

// SaveFolderState writes state atomically to path, readable by the user only. A
// folder with nothing to keep gets no file, but one it has stays, empty: a window
// that merges its changes into it can then tell that all entries were removed
// from a file that went missing. It never writes a file that
// LoadFolderState refuses: beyond the limit on breakpoints it writes the first
// ones and returns an error, and a state that is too large leaves the old file.
// The states of the folders saved longest ago are removed.
func SaveFolderState(path string, state FolderState) error {
	if len(state.Breakpoints) == 0 && len(state.Values) == 0 {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}

	out := FolderState{Folder: folderName(state.Folder), Breakpoints: map[string][]SavedBreakpoint{}, Values: state.Values}
	left, total := maxSavedBreakpoints, 0
	for _, rel := range slices.Sorted(maps.Keys(state.Breakpoints)) {
		bps := state.Breakpoints[rel]
		total += len(bps)
		if n := min(len(bps), left); n > 0 {
			out.Breakpoints[keyOfPath(rel)] = bps[:n]
			left -= n
		}
	}
	// What was typed need not be valid UTF-8, which JSON has to be.
	data, err := json.Marshal(&out, jsontext.WithIndent("  "), json.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return fmt.Errorf("marshal folder state: %w", err)
	}
	data = append(data, '\n')
	if len(data) > maxFolderStateBytes {
		return fmt.Errorf("folder state exceeds %d bytes: %w", maxFolderStateBytes, ErrFileTooLarge)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create folder state directory %q: %w", dir, err)
	}
	if err := atomicWriteFileMode(path, data, 0o600, false); err != nil {
		return err
	}
	removeOldFolderStates(dir, filepath.Base(path))
	if total > maxSavedBreakpoints {
		return fmt.Errorf("only the first %d of %d breakpoints were saved", maxSavedBreakpoints, total)
	}
	return nil
}

// folderName is folder as a state file spells it.
func folderName(folder string) string {
	return strings.ToValidUTF8(filepath.Clean(folder), "\uFFFD")
}

// keyOfPath is the relative path rel as a state file spells it. JSON cannot hold a
// name that is not valid UTF-8, so that is escaped, after a '/' that no relative
// path begins with.
func keyOfPath(rel string) string {
	if utf8.ValidString(rel) {
		return rel
	}
	return "/" + url.PathEscape(rel)
}

// pathOfKey undoes keyOfPath. Any other key is returned as it is.
func pathOfKey(key string) string {
	if escaped, ok := strings.CutPrefix(key, "/"); ok {
		if rel, err := url.PathUnescape(escaped); err == nil && !utf8.ValidString(rel) {
			return rel
		}
	}
	return key
}

// removeOldFolderStates keeps the newest maxFolderStates state files of dir, and
// keep in any case. What cannot be removed stays until the next save.
func removeOldFolderStates(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxFolderStates {
		return
	}
	pattern := strings.Repeat("[0-9a-f]", hex.EncodedLen(sha256.Size)) + ".json"
	var states []fs.FileInfo
	for _, e := range entries {
		if ok, _ := path.Match(pattern, e.Name()); !ok || e.Name() == keep {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			states = append(states, info)
		}
	}
	slices.SortFunc(states, func(a, b fs.FileInfo) int {
		return cmp.Or(a.ModTime().Compare(b.ModTime()), strings.Compare(a.Name(), b.Name()))
	})
	for _, info := range states[:max(len(states)+1-maxFolderStates, 0)] {
		_ = os.Remove(filepath.Join(dir, info.Name()))
	}
}

// ReadSource reads the file rel of the folder root under the rules of
// Manager.OpenFile, without opening a tab. rel has to be spelled as a document ID
// is, so that one file cannot go by two names.
func ReadSource(root, rel string) (string, error) {
	abs, clean, err := SafeJoin(root, rel)
	if err != nil {
		return "", err
	}
	if clean != rel {
		return "", fmt.Errorf("%q is not a clean relative path", rel)
	}
	return readWorkspaceFile(root, abs, clean)
}
