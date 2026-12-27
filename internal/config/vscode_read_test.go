package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeFiles creates files under a new directory and returns it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	addFiles(t, dir, files)
	return dir
}

func addFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
}

func readTheme(t *testing.T, dir, name string) (vscodeThemeFile, error) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	return readVSCodeTheme(root, name)
}

func TestStripJSONC(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"byte order mark", "\ufeff{}", "{}"},
		{"line comment", "{ // a\n}", "{ \n}"},
		{"line comment at the end", "{}// a", "{}"},
		{"block comment", "[1,/* , ] */2]", "[1,2]"},
		{"unterminated block comment", "{}/* a", "{}"},
		{"URL in a string", `["vscode://x"]`, `["vscode://x"]`},
		{"comment marks in a string", `["a /* b */"]`, `["a /* b */"]`},
		{"escaped quote", `["a\"//b"]`, `["a\"//b"]`},
		{"escaped backslash", `["a\\"]//b`, `["a\\"]`},
		{"trailing comma in an object", `{"a":1, }`, `{"a":1 }`},
		{"trailing comma in an array", "[1,\n]", "[1\n]"},
		{"trailing comma before a comment", "[1, // a\n]", "[1 \n]"},
		{"comma in a string", `[",]"]`, `[",]"]`},
		{"needed comma", "[1 , 2]", "[1 , 2]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, string(stripJSONC([]byte(tt.in))))
		})
	}
}

func TestReadVSCodeThemeSkipsOddValues(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{"t.json": `{
		"name": "T", "type": "light",
		"colors": {"a": null, "b": 5, "c": {}, "d": "#111111", "e": "#222222", "e": "#333333"},
		"tokenColors": [5, null, {"scope": 7, "settings": {"foreground": "#444444"}}, {"scope": "x", "settings": {"foreground": "#555555"}}]
	}`})
	f, err := readTheme(t, dir, "t.json")
	require.NoError(t, err)
	assert.Equal(t, "T", f.name)
	assert.Equal(t, "light", f.kind)
	assert.Equal(t, map[string]string{"d": "#111111", "e": "#333333"}, f.colors)
	assert.Equal(t, []vscodeTokenRule{{[]string{"x"}, "#555555"}}, f.rules)
}

func TestReadVSCodeThemeScopes(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{"t.json": `{"tokenColors": [
		{"scope": "a, b,", "settings": {"foreground": "#1"}},
		{"scope": ["c", " d "], "settings": {"foreground": "#2"}},
		{"settings": {"foreground": "#3"}},
		{"scope": "e", "settings": {"fontStyle": "bold"}},
		{"scope": "f"}
	]}`})
	f, err := readTheme(t, dir, "t.json")
	require.NoError(t, err)
	assert.Equal(t, []vscodeTokenRule{
		{[]string{"a", "b"}, "#1"},
		{[]string{"c", "d"}, "#2"},
		{nil, "#3"},
	}, f.rules)
}

func TestReadVSCodeThemeSloppyRules(t *testing.T) {
	t.Parallel()
	for name, settings := range map[string]string{
		"duplicate key": `"fontStyle": "", "fontStyle": "bold", "foreground": "#1"`,
		"invalid UTF-8": "\"fontStyle\": \"\xff\", \"foreground\": \"#1\"",
	} {
		dir := writeFiles(t, map[string]string{"t.json": `{"tokenColors": [{"scope": "a", "settings": {` + settings + `}}]}`})
		f, err := readTheme(t, dir, "t.json")
		require.NoError(t, err, name)
		assert.Equal(t, []vscodeTokenRule{{[]string{"a"}, "#1"}}, f.rules, name)
	}
}

func TestReadVSCodeThemeInclude(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{
		"themes/child.json": `{"include": "./base/parent.json", "colors": {"a": "#1"}, "tokenColors": [{"scope": "s", "settings": {"foreground": "#1"}}]}`,
		"themes/base/parent.json": `{"include": "../root.json", "type": "dark",
			"colors": {"a": "#2", "b": "#2"}, "tokenColors": [{"scope": "s", "settings": {"foreground": "#2"}}]}`,
		"themes/root.json": `{"colors": {"c": "#3"}}`,
	})
	f, err := readTheme(t, dir, "themes/child.json")
	require.NoError(t, err)
	assert.Equal(t, "dark", f.kind)
	assert.Equal(t, map[string]string{"a": "#1", "b": "#2", "c": "#3"}, f.colors)
	assert.Equal(t, []vscodeTokenRule{{[]string{"s"}, "#2"}, {[]string{"s"}, "#1"}}, f.rules)
}

func TestReadVSCodeThemeIncludeLimits(t *testing.T) {
	t.Parallel()
	outer := writeFiles(t, map[string]string{
		"outside.json":     `{"colors": {}}`,
		"ext/escape.json":  `{"include": "../outside.json"}`,
		"ext/cycle.json":   `{"include": "cycle.json"}`,
		"ext/symlink.json": `{"include": "link.json"}`,
		"ext/chain9.json":  `{"colors": {}}`,
	})
	dir := filepath.Join(outer, "ext")
	for i := range 9 {
		addFiles(t, dir, map[string]string{fmt.Sprintf("chain%d.json", i): fmt.Sprintf(`{"include": "chain%d.json"}`, i+1)})
	}
	require.NoError(t, os.Symlink(filepath.Join(outer, "outside.json"), filepath.Join(dir, "link.json")))

	for _, name := range []string{"escape.json", "cycle.json", "symlink.json", "chain0.json"} {
		_, err := readTheme(t, dir, name)
		assert.Error(t, err, name)
	}
	_, err := readTheme(t, dir, "chain1.json")
	assert.NoError(t, err, "eight includes are allowed")
}

func TestReadVSCodeThemeRejects(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{
		"folder.json/x": "",
		"big.json":      `{"colors": {}}` + strings.Repeat(" ", maxCustomThemeBytes),
		"array.json":    "[]",
		"other.json":    `{"name": "not a theme"}`,
		"broken.json":   `{"colors": `,
	})
	for _, name := range []string{"folder.json", "big.json", "array.json", "other.json", "broken.json", "missing.json"} {
		_, err := readTheme(t, dir, name)
		assert.Error(t, err, name)
	}
}

func TestReadVSCodeThemeTmTheme(t *testing.T) {
	t.Parallel()
	dir := writeFiles(t, map[string]string{"t.json": `{"colors": {"a": "#1"}, "tokenColors": "./x.tmTheme"}`})
	f, err := readTheme(t, dir, "t.json")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"a": "#1"}, f.colors)
	assert.Empty(t, f.rules)
}
