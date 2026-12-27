package workspace

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	sessionAppDirName = "ayra-ide"
	sessionFileName   = "session.json"
	maxSessionBytes   = 1 << 20 // 1 MiB safety cap for session.json files
)

// SessionState captures the last opened workspace folder and its open file
// tabs so Ayra IDE can restore the user's editing context on next launch.
type SessionState struct {
	LastFolder string   `json:"last_folder,omitempty"`
	OpenTabs   []string `json:"open_tabs,omitempty"`
	ActiveTab  string   `json:"active_tab,omitempty"`
	// Folds are the folded parts of the open tabs, by relative path.
	Folds map[string][]Fold `json:"folds,omitempty"`
}

// Clone returns a copy of s so callers can mutate OpenTabs and Folds
// independently. The fold lists themselves are shared, as nothing changes them.
func (s SessionState) Clone() SessionState {
	out := s
	out.OpenTabs = slices.Clone(s.OpenTabs)
	out.Folds = maps.Clone(s.Folds)
	return out
}

// DefaultSessionPath resolves the per-user session file location under
// os.UserConfigDir()/ayra-ide/session.json.
func DefaultSessionPath() (string, error) {
	baseDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(baseDir, sessionAppDirName, sessionFileName), nil
}

// LoadSession reads and normalizes a persisted session JSON file from path.
//
// A missing file returns a zero SessionState with no warnings or error.
// Malformed JSON returns a zero SessionState alongside a warning and nil error
// so startup is never blocked. Non-regular files, files exceeding 1 MiB
// (ErrFileTooLarge), and other I/O errors are returned wrapped.
func LoadSession(path string) (SessionState, []string, error) {
	if strings.TrimSpace(path) == "" {
		return SessionState{}, nil, fmt.Errorf("empty session path")
	}

	cleanPath := filepath.Clean(path)
	preInfo, err := os.Stat(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SessionState{}, nil, nil
		}
		return SessionState{}, nil, fmt.Errorf("stat session %q: %w", cleanPath, err)
	}
	if !preInfo.Mode().IsRegular() {
		return SessionState{}, nil, fmt.Errorf("session %q is not a regular file", cleanPath)
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SessionState{}, nil, nil
		}
		return SessionState{}, nil, fmt.Errorf("open session %q: %w", cleanPath, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return SessionState{}, nil, fmt.Errorf("stat session %q: %w", cleanPath, err)
	}
	if !info.Mode().IsRegular() {
		return SessionState{}, nil, fmt.Errorf("session %q is not a regular file", cleanPath)
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	if err != nil {
		return SessionState{}, nil, fmt.Errorf("read session %q: %w", cleanPath, err)
	}
	if len(raw) > maxSessionBytes {
		return SessionState{}, nil, fmt.Errorf("session %q exceeds %d bytes: %w", cleanPath, maxSessionBytes, ErrFileTooLarge)
	}

	var state SessionState
	if err := json.Unmarshal(raw, &state); err != nil {
		warn := fmt.Sprintf("failed to parse session %q (%v); ignoring saved session", cleanPath, err)
		return SessionState{}, []string{warn}, nil
	}

	return normalizeSessionState(state), nil, nil
}

// SaveSession normalizes state and writes it atomically to path using
// deterministic, indented JSON with 0600 file permissions. Parent directories
// are created as needed.
func SaveSession(path string, state SessionState) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("empty session path")
	}

	cleanPath := filepath.Clean(path)
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create session directory %q: %w", dir, err)
	}

	norm := normalizeSessionState(state)
	data, err := json.Marshal(&norm, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}
	data = append(data, '\n')

	return atomicWriteFileMode(cleanPath, data, 0o600, false)
}

func normalizeSessionState(state SessionState) SessionState {
	out := SessionState{
		LastFolder: strings.TrimSpace(state.LastFolder),
		ActiveTab:  strings.TrimSpace(state.ActiveTab),
	}
	for _, raw := range state.OpenTabs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || slices.Contains(out.OpenTabs, trimmed) {
			continue
		}
		out.OpenTabs = append(out.OpenTabs, trimmed)
	}
	for rel, folds := range state.Folds {
		if len(folds) == 0 || !slices.Contains(out.OpenTabs, rel) {
			continue
		}
		if out.Folds == nil {
			out.Folds = map[string][]Fold{}
		}
		out.Folds[rel] = folds
	}
	return out
}
