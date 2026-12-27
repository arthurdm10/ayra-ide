package config

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// maxVSCodeIncludes is how many files a theme may include, one from another.
const maxVSCodeIncludes = 8

// vscodeTokenRule colors the TextMate scopes that its selectors match. A rule
// without scopes sets the default color.
type vscodeTokenRule struct {
	scopes     []string
	foreground string
}

// vscodeThemeFile is a VS Code color theme with its includes merged in. Values
// that VS Code would ignore are left out; colors are not validated.
type vscodeThemeFile struct {
	name, kind string // the "name" and "type" fields
	colors     map[string]string
	rules      []vscodeTokenRule // later rules win
}

// stripJSONC turns the JSON dialect of VS Code into JSON: it removes a byte
// order mark, comments and trailing commas.
func stripJSONC(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	out := make([]byte, 0, len(data))
	comma := -1 // index in out of a comma that nothing has followed yet
	for i := 0; i < len(data); {
		rest := data[i:]
		switch c := data[i]; {
		case c == '"':
			end := i + 1
			for end < len(data) && data[end] != '"' {
				if data[end] == '\\' {
					end++
				}
				end++
			}
			end = min(end+1, len(data))
			out = append(out, data[i:end]...)
			i, comma = end, -1
		case bytes.HasPrefix(rest, []byte("//")):
			if n := bytes.IndexByte(rest, '\n'); n >= 0 {
				i += n
			} else {
				i = len(data)
			}
		case bytes.HasPrefix(rest, []byte("/*")):
			if n := bytes.Index(rest[2:], []byte("*/")); n >= 0 {
				i += n + 4
			} else {
				i = len(data)
			}
		default:
			switch c {
			case ' ', '\t', '\r', '\n':
			case ',':
				comma = len(out)
			case '}', ']':
				if comma >= 0 {
					out = append(out[:comma], out[comma+1:]...)
				}
				comma = -1
			default:
				comma = -1
			}
			out = append(out, c)
			i++
		}
	}
	return out
}

// unmarshalJSONC decodes data as leniently as VS Code reads its own files.
func unmarshalJSONC(data []byte, v any) error {
	return json.Unmarshal(stripJSONC(data), v, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
}

// readRootFile reads a regular file of at most maxCustomThemeBytes inside root.
func readRootFile(root *os.Root, name string) ([]byte, error) {
	// Stat via Root before Open so escaping symlinks and special files (such as
	// FIFOs or directories) are rejected without blocking on Open.
	preInfo, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !preInfo.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}

	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxCustomThemeBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCustomThemeBytes {
		return nil, fmt.Errorf("exceeds maximum size of %d bytes", maxCustomThemeBytes)
	}
	return raw, nil
}

// readVSCodeTheme reads the theme at name, a slash-separated path in root, and
// the files it includes, none of which may be outside root.
func readVSCodeTheme(root *os.Root, name string) (vscodeThemeFile, error) {
	return readVSCodeThemeDepth(root, path.Clean(name), 0)
}

func readVSCodeThemeDepth(root *os.Root, name string, depth int) (vscodeThemeFile, error) {
	if depth > maxVSCodeIncludes {
		return vscodeThemeFile{}, fmt.Errorf("more than %d included files", maxVSCodeIncludes)
	}
	data, err := readRootFile(root, name)
	if err != nil {
		return vscodeThemeFile{}, fmt.Errorf("read %s: %w", name, err)
	}
	var raw struct {
		Name        string                    `json:"name"`
		Type        string                    `json:"type"`
		Include     string                    `json:"include"`
		Colors      map[string]jsontext.Value `json:"colors"`
		TokenColors jsontext.Value            `json:"tokenColors"`
	}
	if err := unmarshalJSONC(data, &raw); err != nil {
		return vscodeThemeFile{}, fmt.Errorf("parse %s: %w", name, err)
	}
	if raw.Include == "" && raw.Colors == nil && raw.TokenColors == nil {
		return vscodeThemeFile{}, fmt.Errorf("%s is not a VS Code color theme", name)
	}

	out := vscodeThemeFile{colors: make(map[string]string, len(raw.Colors))}
	if raw.Include != "" {
		out, err = readVSCodeThemeDepth(root, path.Join(path.Dir(name), raw.Include), depth+1)
		if err != nil {
			return vscodeThemeFile{}, err
		}
	}
	if raw.Name != "" {
		out.name = raw.Name
	}
	if raw.Type != "" {
		out.kind = raw.Type
	}
	for key, value := range raw.Colors {
		var s string
		if value.Kind() == '"' && json.Unmarshal(value, &s) == nil {
			out.colors[key] = s
		}
	}
	out.rules = append(out.rules, parseTokenRules(raw.TokenColors)...)
	return out, nil
}

// parseTokenRules returns the usable rules of a "tokenColors" value. The value
// can also name a .tmTheme file, which is not supported.
func parseTokenRules(value jsontext.Value) []vscodeTokenRule {
	var entries []jsontext.Value
	if value.Kind() != '[' || unmarshalJSONC(value, &entries) != nil {
		return nil
	}
	var rules []vscodeTokenRule
	for _, entry := range entries {
		var raw struct {
			Scope    jsontext.Value `json:"scope"`
			Settings struct {
				Foreground string `json:"foreground"`
			} `json:"settings"`
		}
		if unmarshalJSONC(entry, &raw) != nil || raw.Settings.Foreground == "" {
			continue
		}
		scopes, ok := parseScopes(raw.Scope)
		if ok {
			rules = append(rules, vscodeTokenRule{scopes, raw.Settings.Foreground})
		}
	}
	return rules
}

// parseScopes reads a scope that is absent, a comma-separated string or a list.
func parseScopes(value jsontext.Value) ([]string, bool) {
	var list []string
	switch value.Kind() {
	case '"':
		var s string
		if json.Unmarshal(value, &s) != nil {
			return nil, false
		}
		list = strings.Split(s, ",")
	case '[':
		if json.Unmarshal(value, &list) != nil {
			return nil, false
		}
	default:
		return nil, value == nil
	}
	var scopes []string
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			scopes = append(scopes, s)
		}
	}
	return scopes, len(scopes) > 0
}
