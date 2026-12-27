package config

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// VSCodeEditor says where one editor of the VS Code family keeps its themes and
// settings. Paths that do not exist are ignored.
type VSCodeEditor struct {
	Name          string
	ExtensionDirs []string
	SettingsPath  string
}

// VSCodeTheme is a VS Code theme converted and ready to preview or save. Treat
// it as read-only: its slices are shared.
type VSCodeTheme struct {
	Name     string
	Editors  []string // where it was found; empty for a file the user opened
	InUse    []string // editors that currently use it
	Original Palette
	Issues   []string // colors that are hard to read: those that Improved changes, and Unfixed
	Improved Palette
	Unfixed  []string // ContrastIssues of Improved
	Replaces string   // name of the saved theme that importing it overwrites, or ""
}

// ScanVSCodeThemes converts every theme installed in editors. Themes in use come
// first, in the order of editors, then the rest by name; one found several times
// with the same colors is listed once. skipped counts themes that could not be
// read. It reads many files, so call it off the UI goroutine; it returns nothing
// when ctx is canceled.
func ScanVSCodeThemes(ctx context.Context, editors []VSCodeEditor) (themes []VSCodeTheme, skipped int) {
	type identity struct {
		name    string
		palette Palette
	}
	index := make(map[identity]int)
	add := func(editor string, inUse bool, name string, p Palette) {
		id := identity{name, p}
		i, ok := index[id]
		if !ok {
			i = len(themes)
			index[id] = i
			themes = append(themes, VSCodeTheme{Name: name, Original: p})
		}
		th := &themes[i]
		if !slices.Contains(th.Editors, editor) {
			th.Editors = append(th.Editors, editor)
		}
		if inUse && !slices.Contains(th.InUse, editor) {
			th.InUse = append(th.InUse, editor)
		}
	}

	for _, ed := range editors {
		current := currentVSCodeTheme(ed.SettingsPath)
		for _, dir := range ed.ExtensionDirs {
			for _, ext := range listExtensions(dir) {
				if ctx.Err() != nil {
					return nil, 0
				}
				skipped += readExtension(ext, func(id, name string, p Palette) {
					add(ed.Name, current != "" && (current == id || current == name), name, p)
				})
			}
		}
	}

	rank := func(th VSCodeTheme) int {
		for i, ed := range editors {
			if slices.Contains(th.InUse, ed.Name) {
				return i
			}
		}
		return len(editors)
	}
	slices.SortStableFunc(themes, func(a, b VSCodeTheme) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	for i := range themes {
		if ctx.Err() != nil {
			return nil, 0
		}
		themes[i].checkContrast()
	}
	return themes, skipped
}

// OpenVSCodeTheme converts the theme file at path, which may include files from
// its own folder. For a symlink that is the folder of the file it points to.
func OpenVSCodeTheme(path string) (VSCodeTheme, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return VSCodeTheme{}, err
	}
	dir, file := filepath.Split(resolved)
	root, err := os.OpenRoot(cmp.Or(dir, "."))
	if err != nil {
		return VSCodeTheme{}, fmt.Errorf("open theme folder: %w", err)
	}
	defer func() { _ = root.Close() }()

	f, err := readVSCodeTheme(root, file)
	if err != nil {
		return VSCodeTheme{}, err
	}
	base := filepath.Base(path)
	stem := strings.TrimSuffix(strings.TrimSuffix(base, filepath.Ext(base)), "-color-theme")
	th := VSCodeTheme{Name: cmp.Or(strings.TrimSpace(f.name), stem), Original: convertVSCodeTheme(f, "")}
	th.checkContrast()
	return th, nil
}

func (th *VSCodeTheme) checkContrast() {
	th.Improved, th.Unfixed = ImproveContrast(th.Original)
	th.Issues = nil
	for _, key := range paletteKeys {
		if th.Original.TokenHex(key) != th.Improved.TokenHex(key) || slices.Contains(th.Unfixed, key) {
			th.Issues = append(th.Issues, key)
		}
	}
}

// currentVSCodeTheme returns the theme chosen in a settings.json, or "".
func currentVSCodeTheme(settingsPath string) string {
	if settingsPath == "" {
		return ""
	}
	data, err := os.ReadFile(settingsPath) // often a symlink into a dotfiles folder
	if err != nil {
		return ""
	}
	var settings struct {
		Theme string `json:"workbench.colorTheme"`
	}
	if unmarshalJSONC(data, &settings) != nil {
		return ""
	}
	return settings.Theme
}

// listExtensions returns the folders of the extensions installed in dir, without
// the ones that VS Code has uninstalled but not deleted yet.
func listExtensions(dir string) []string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	var obsolete map[string]bool
	decodeRootFile(root, ".obsolete", &obsolete)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !obsolete[e.Name()] {
			out = append(out, filepath.Join(dir, e.Name())) // may be a symlink to a folder
		}
	}
	return out
}

// readExtension calls add for every theme that the extension at dir contributes
// and returns how many could not be read. Files outside dir are out of reach.
func readExtension(dir string, add func(id, name string, p Palette)) (skipped int) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0
	}
	defer func() { _ = root.Close() }()

	var manifest struct {
		Contributes struct {
			Themes []struct {
				ID      string `json:"id"`
				Label   string `json:"label"`
				UITheme string `json:"uiTheme"`
				Path    string `json:"path"`
			} `json:"themes"`
		} `json:"contributes"`
	}
	if !decodeRootFile(root, "package.json", &manifest) || len(manifest.Contributes.Themes) == 0 {
		return 0
	}
	var translations map[string]any
	decodeRootFile(root, "package.nls.json", &translations)

	for _, t := range manifest.Contributes.Themes {
		f, err := readVSCodeTheme(root, t.Path)
		if err != nil {
			skipped++
			continue
		}
		name := t.Label
		if key, ok := strings.CutPrefix(name, "%"); ok {
			if s, ok := translations[strings.TrimSuffix(key, "%")].(string); ok {
				name = s
			}
		}
		name = cmp.Or(strings.TrimSpace(name), t.ID, f.name, filepath.Base(dir))
		add(cmp.Or(t.ID, t.Label), name, convertVSCodeTheme(f, t.UITheme))
	}
	return skipped
}

// decodeRootFile decodes a JSON file of VS Code into v and reports whether it could.
func decodeRootFile(root *os.Root, name string, v any) bool {
	data, err := readRootFile(root, name)
	return err == nil && unmarshalJSONC(data, v) == nil
}
