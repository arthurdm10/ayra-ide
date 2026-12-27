package config

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	vscodeThemePrefix = "vscode-" // keeps imports apart from built-in and handmade themes
	maxThemeSlug      = 56
)

// VSCodeThemeID returns the theme ID, and so the file name, under which a VS
// Code theme called name is saved. Similar names can share an ID.
func VSCodeThemeID(name string) string {
	var b strings.Builder
	for _, r := range strings.ReplaceAll(strings.ToLower(name), "+", "plus") {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	slug := b.String()
	slug = strings.Trim(slug[:min(len(slug), maxThemeSlug)], "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(name))
		slug = fmt.Sprintf("%x", sum[:4])
	}
	return vscodeThemePrefix + slug
}

// SavedThemeName returns the display name of the custom theme id in themesDir,
// which is the ID for a file that cannot be used, or "" when there is none.
func SavedThemeName(id, themesDir string) string {
	if p, _ := loadCustomPalette(id, themesDir); p.ID == id {
		return p.Name
	}
	if themesDir != "" {
		if _, err := os.Lstat(filepath.Join(themesDir, id+".json")); err == nil {
			return id
		}
	}
	return ""
}

// SaveVSCodeTheme writes p as a custom theme called name and returns its ID. It
// replaces an earlier import with the same ID. The file sets every color, so
// later changes to the built-in themes do not alter it.
func SaveVSCodeTheme(themesDir, name string, p Palette) (string, error) {
	if strings.TrimSpace(themesDir) == "" {
		return "", errors.New("no themes folder to save in")
	}
	file := CustomThemeFile{Name: name, Dark: p.Dark, Colors: make(map[string]string, len(paletteKeys))}
	for _, key := range paletteKeys {
		file.Colors[key] = p.TokenHex(key)
	}
	data, err := json.Marshal(&file, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return "", fmt.Errorf("encode theme %q: %w", name, err)
	}
	id := VSCodeThemeID(name)
	if err := writeFileAtomic(filepath.Join(themesDir, id+".json"), append(data, '\n')); err != nil {
		return "", fmt.Errorf("save theme %q: %w", name, err)
	}
	return id, nil
}
