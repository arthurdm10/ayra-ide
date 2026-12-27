# Import VS Code Themes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a user pick a VS Code theme in Ayra, preview it with and without improved contrast, and save it as an ordinary Ayra theme.

**Architecture:** `internal/config` finds, reads, converts and fixes themes. One background scan returns every theme fully converted, so choosing one in the dialog needs no disk access. `internal/app` runs the scan and save and publishes immutable state; `internal/ui/panels` draws the dialog.

**Tech Stack:** Go 1.27.5, `encoding/json/v2` + `jsontext`, Gio, testify.

**Spec:** `docs/superpowers/specs/2026-12-27-import-vscode-themes-design.md`

## Global Constraints

- Before editing `.go` files, use the `use-modern-go` skill. No new dependency; `go.mod` does not change.
- `internal/config` and `internal/app` must not import `gioui.org` or `gvcode`.
- No disk access, conversion or tokenizing inside `Layout`.
- Tests use testify only. Fixtures are handwritten, never copied from published themes. Tests never read the real home directory or open a real dialog.
- Theme files: regular files, at most 1 MiB (`maxCustomThemeBytes`).
- Contrast limits: 4.5:1 for text, 3:1 for markers and focus rings.
- **Improve contrast** is off by default.
- Saved as `themes/vscode-<name>.json` in the `CustomThemeFile` format, written atomically.
- Comments explain why; none start with `ponytail:`. Exported names have doc comments.
- Use `-tags novulkan` for every build and test.

## Review Focus

Each line has a test in the task named.

1. An extension folder that is a symlink (Nix, dotfile managers): its themes are listed. (Task 4)
2. A color that is `null`, empty or fully transparent, such as `"focusBorder": "#00000000"`: treated as unset, so the focus ring stays visible. (Task 3)
3. Importing again over the theme already in use: the window shows the new colors at once. (Task 5)
4. High Contrast on: the user is told why the imported theme does not appear. (Task 6)
5. Large UI scale in a small window: Import and Cancel stay reachable. (Task 6)

## Files

| File | Responsibility |
| --- | --- |
| `internal/config/contrast.go` | Shared contrast rules, checking and fixing |
| `internal/config/vscode_read.go` | Tolerant JSON and `include` |
| `internal/config/vscode_convert.go` | VS Code colors to `Palette` |
| `internal/config/vscode_scan.go`, `vscode_paths_linux.go`, `vscode_paths_other.go` | Finding installed themes |
| `internal/config/vscode_save.go` | Theme ID and saving |
| `internal/app/theme_import.go` | Background work and state |
| `internal/ui/panels/theme_import.go` | Dialog and preview |

Each `.go` file above gets a matching `_test.go`, except the path files.

---

### Task 1: Shared contrast rules and fixer

**Files:** Create `internal/config/contrast.go`, `contrast_fix_test.go`. Modify `internal/config/contrast_test.go`.

**Interfaces — Produces:**

```go
type contrastPair struct {
	name   string
	fg, bg func(Palette) color.NRGBA // bg is already flattened
	move   string // token to lighten or darken
	tint   string // translucent token to fade first, or ""
	text   bool   // 4.5 when true, otherwise 3
}
var contrastPairs []contrastPair
func relativeLuminance(c color.NRGBA) float64
func contrastRatio(a, b color.NRGBA) float64
func over(fg, bg color.NRGBA) color.NRGBA
// ContrastIssues returns the palette keys that are hard to read, in PaletteKeys order.
func ContrastIssues(p Palette) []string
// ImproveContrast returns p with readable colors, and the keys it could not fix.
func ImproveContrast(p Palette) (Palette, []string)
```

- [ ] **Step 1: Move the pair list and the three helpers** out of `contrast_test.go`, unchanged in content. Rules for the new fields:
  - `move` is the foreground token, except for "Bg on Accent/Success/Warning/Danger", where it is the accent or status token. Moving `bg` would shift a surface under everything else.
  - `tint` is the selection, active line, current instruction or flag background in the pair. For the two-layer pairs it is `active_rip_bg`.
  - `TestBuiltinThemesMeetContrast` walks `contrastPairs`. High-contrast themes still require 7.0 for text pairs, except "Text on TutorialHighlight", which stays 4.5.
- [ ] **Step 2: Run** `go test -tags novulkan -count=1 -run TestBuiltinThemesMeetContrast ./internal/config/`. Expected: PASS with the same number of subtests as before the move (count with `-v | grep -c '^    --- PASS\|^        --- PASS'`).
- [ ] **Step 3: Write the failing tests**

```go
func TestImproveContrastLeavesReadableThemesAlone(t *testing.T) // each built-in: no issues, result equal to input, nothing unfixed
func TestImproveContrastFixesFaintComment(t *testing.T) {
	p := tokyoNightPalette()
	p.Comment = color.NRGBA{R: 0x2a, G: 0x2e, B: 0x45, A: 0xff}
	require.Equal(t, []string{"comment"}, ContrastIssues(p))
	got, unfixed := ImproveContrast(p)
	assert.Empty(t, unfixed)
	assert.Empty(t, ContrastIssues(got))
	got.Comment = p.Comment
	assert.Equal(t, p, got, "only the comment may change")
}
func TestImproveContrastFadesTintBeforeText(t *testing.T) // tokyo-night with SelectionBg #c0caf5ff: SelectionBg.A drops, Text is unchanged, no issues left
func TestImproveContrastDarkensOnLightTheme(t *testing.T)  // paper-light with Number #ffe08a: luminance of Number falls, no issues left
func TestImproveContrastReportsImpossible(t *testing.T)    // EditorBg #ffffff, PanelBg #000000, HeaderBg #777777: no single color passes on all three, so "text" is in unfixed
func TestImproveContrastNeverHidesFailure(t *testing.T)    // 500 random palettes, fixed seed: ContrastIssues(got) equals unfixed, and a second ImproveContrast call never adds an issue
```

- [ ] **Step 4: Run them.** Expected: FAIL, undefined functions.
- [ ] **Step 5: Implement.** Repeat up to three rounds, stopping when there are no issues:
  1. For a failing pair whose foreground passes on the background without the tint, lower the tint's alpha in steps of 8, to no less than `0x20`, until the pair passes.
  2. For each failing `move` token, accent and status tokens first and then `PaletteKeys` order, change HSL lightness by 1/255 at a time in both directions. Take the smallest step that passes all pairs moving that token. If none does, take the step with the best worst-case ratio.

  Always test the rounded 8-bit color. `unfixed` is `ContrastIssues` of the final palette.
- [ ] **Step 6: Run** the package tests. Expected: PASS.
- [ ] **Step 7: Commit** `feat(config): share contrast rules and add a contrast fixer`

### Task 2: Tolerant theme reader

**Files:** Create `internal/config/vscode_read.go`, `vscode_read_test.go`.

**Interfaces — Produces:**

```go
type vscodeTokenRule struct {
	scopes     []string // trimmed; split from a string, comma list or array
	foreground string
}
type vscodeThemeFile struct {
	name, kind string // the "name" and "type" fields
	colors     map[string]string
	rules      []vscodeTokenRule
}
func stripJSONC(data []byte) []byte // removes a BOM, comments and trailing commas, never inside strings
func unmarshalJSONC(data []byte, v any) error // strips, then decodes with jsontext.AllowDuplicateNames(true)
func readRootFile(root *os.Root, name string) ([]byte, error) // regular file, size cap
func readVSCodeTheme(root *os.Root, name string) (vscodeThemeFile, error) // follows include
```

- [ ] **Step 1: Write the failing tests**

```go
func TestStripJSONC(t *testing.T) // table: BOM; // and /* */; `"vscode://x"` and `"a /* b */"` kept; `\"` before //; trailing comma before } and ], also with a comment between
func TestReadVSCodeThemeSkipsOddValues(t *testing.T) // colors holding null, 5, {} and one good value: only the good value remains, no error; duplicate keys: the last wins
func TestReadVSCodeThemeScopes(t *testing.T)         // "a, b", ["a","b"], a missing scope, and a rule without foreground (dropped)
func TestReadVSCodeThemeInclude(t *testing.T)        // child color replaces parent's; parent rules come before child rules
func TestReadVSCodeThemeIncludeLimits(t *testing.T)  // a cycle, a chain of 9, "../outside.json", and a symlink out of the root each return an error
func TestReadVSCodeThemeRejects(t *testing.T)        // directory, FIFO (must not block), 1 MiB + 1 byte, "[]", and {} with neither colors nor tokenColors nor include
func TestReadVSCodeThemeTmTheme(t *testing.T)        // "tokenColors": "./x.tmTheme": colors are read, rules are empty, no error
```

- [ ] **Step 2: Run** `go test -tags novulkan -count=1 -run 'JSONC|ReadVSCode' ./internal/config/`. Expected: FAIL, undefined.
- [ ] **Step 3: Implement.** Decode `colors` as `map[string]jsontext.Value` and each token rule separately, so one bad entry cannot fail the file. `include` is relative to the including file; allow 8 levels. Refactor `readCustomThemeFile` to call `readRootFile`.
- [ ] **Step 4: Run** the package tests. Expected: PASS.
- [ ] **Step 5: Commit** `feat(config): read VS Code theme files`

### Task 3: Convert to an Ayra palette

**Files:** Create `internal/config/vscode_convert.go`, `vscode_convert_test.go`.

**Interfaces**
- Consumes: `vscodeThemeFile`, `over`, `relativeLuminance`.
- Produces: `func convertVSCodeTheme(f vscodeThemeFile, uiTheme string) Palette` (`ID` and `Name` left empty) and `func parseVSCodeColor(s string) (color.NRGBA, bool)` (`#RGB`, `#RGBA`, `#RRGGBB`, `#RRGGBBAA`; false for anything else or alpha below `0x10`).

**Rules**
- `mix(a, b, t)` is a linear blend. `E` is the editor background and `T` the text color.
- `Dark` is `relativeLuminance(E) < 0.18`.
- Missing `E`/`T`: by `uiTheme`, else by `kind`: light `#ffffff`/`#000000`, high-contrast dark `#000000`/`#ffffff`, otherwise `#1e1e1e`/`#d4d4d4`.
- Flatten every color over `E`, except the five tints: `selection_bg`, `active_line_bg`, `active_rip_bg`, `flag_on_bg`, `flag_off_bg`.
- An opaque selection, line or instruction tint becomes the translucent color with the smallest alpha of at least `0x80` that gives the same result over `E`.

| Token | Keys in order | Otherwise |
| --- | --- | --- |
| `editor_bg` / `text` | `editor.background` / `editor.foreground`, `foreground` | defaults above |
| `bg` | `activityBar.background`, `sideBar.background` | `mix(E,T,.06)` |
| `panel_bg` | `sideBar.background`, `panel.background` | `mix(E,T,.03)` |
| `header_bg` | `editorGroupHeader.tabsBackground`, `titleBar.activeBackground` | `mix(E,T,.08)` |
| `border` | `panel.border`, `sideBar.border`, `editorGroup.border`, `widget.border` | `mix(E,T,.2)` |
| `text_muted` | `descriptionForeground`, `tab.inactiveForeground` | `mix(T,E,.35)` |
| `line_num` | `editorLineNumber.foreground` | `text_muted` |
| `selection_bg` | `editor.selectionBackground` | accent, alpha `0x40` |
| `active_line_bg` | `editor.lineHighlightBackground` | `T`, alpha `0x10` |
| `accent` | `textLink.foreground`, `button.background`, `focusBorder` | base theme |
| `focus_ring` | `focusBorder` | accent |
| `success` | `testing.iconPassed`, `gitDecoration.untrackedResourceForeground`, `terminal.ansiGreen` | base theme |
| `warning` | `editorWarning.foreground`, `list.warningForeground`, `terminal.ansiYellow` | base theme |
| `danger` | `editorError.foreground`, `errorForeground`, `terminal.ansiRed` | base theme |
| `active_rip_bg` | `editor.stackFrameHighlightBackground` | warning, alpha `0x40` |
| `breakpoint_dot` | `debugIcon.breakpointForeground` | danger |
| `reg_changed` | none | warning |
| `flag_on_bg` / `flag_on_fg` | none | success at alpha `0x33` / success |
| `flag_off_bg` / `flag_off_fg` | none | muted at alpha `0x1f` / muted |

`accent` prefers the link color because Ayra draws accent as text, and button backgrounds are often too dark for that. A `bg`, `panel_bg` or `header_bg` whose brightness class (dark or light, by the 0.18 limit) differs from `E` uses its "Otherwise" value.

Syntax tokens try each target in order. A selector matches when it equals the target or is a dotted prefix of it, and is no shorter than the minimum. The longest selector wins, then the later rule. Selectors containing a space are ignored.

| Token | Targets (minimum selector) |
| --- | --- |
| `mnemonic` | `keyword.mnemonic` (`keyword`), `keyword.control` (`keyword.control`) |
| `register` | `variable.language.register` (`variable.language`), `constant.language.register` (`constant.language`), `variable.other` (`variable`) |
| `directive` | `keyword.control.directive` (`keyword.control.directive`), `meta.preprocessor` (`meta.preprocessor`), `storage.type` (`storage`), `keyword.control` (`keyword`) |
| `label` | `entity.name.function` (`entity.name.function`), `entity.name.type` (`entity.name`) |
| `number` | `constant.numeric` (`constant`) |
| `string` | `string.quoted` (`string`) |
| `comment` | `comment.line` (`comment`) |

A syntax token without a match uses the rule for no scope if there is one, otherwise `T`. If the theme has no usable rules at all, syntax tokens come from the base theme.

- [ ] **Step 1: Write the failing tests**

```go
func TestParseVSCodeColor(t *testing.T)                     // "#abc" -> aabbcc; "#abcd" -> aabbccdd; "#00000000", "", "red", "#12345" -> false
func TestConvertVSCodeThemeMapsColors(t *testing.T)         // one fixture that sets the first key of every row; assert TokenHex for all 29 keys
func TestConvertVSCodeThemeFallbacks(t *testing.T)          // only editor.background and foreground set; assert every "Otherwise" value
func TestConvertVSCodeThemeIgnoresWrongType(t *testing.T)   // kind "dark", E #e6e7ed: Dark is false
func TestConvertVSCodeThemeReplacesDarkSidebar(t *testing.T) // light E, sideBar.background #1f1f1f: PanelBg == mix(E,T,.03)
func TestConvertVSCodeThemeTransparentFocusBorder(t *testing.T) // "#00000000": FocusRing == Accent
func TestConvertVSCodeThemeFlattens(t *testing.T)           // translucent comment: A == 0xff and equals over(comment, E)
func TestConvertVSCodeThemeOpaqueSelection(t *testing.T)    // A < 0xff, over(SelectionBg, E) within 1 per channel of the original
func TestConvertVSCodeThemeScopePrecedence(t *testing.T)    // longest wins; later wins a tie; "source.js keyword" ignored; storage beats keyword for directive
```

- [ ] **Step 2: Run** `go test -tags novulkan -count=1 -run VSCode ./internal/config/`. Expected: FAIL, undefined.
- [ ] **Step 3: Implement** the tables as package-level data with one lookup function for each.
- [ ] **Step 4: Run** the package tests. Expected: PASS.
- [ ] **Step 5: Commit** `feat(config): convert VS Code colors to a palette`

### Task 4: Find installed themes

**Files:** Create `internal/config/vscode_scan.go`, `vscode_scan_test.go`, `vscode_paths_linux.go`, `vscode_paths_other.go`.

**Interfaces**
- Consumes: Tasks 1–3.
- Produces:

```go
// VSCodeEditor says where one editor keeps its themes and settings.
type VSCodeEditor struct {
	Name          string
	ExtensionDirs []string
	SettingsPath  string
}
// VSCodeTheme is a theme converted and ready to preview. Treat it as read-only.
type VSCodeTheme struct {
	Name     string
	Editors  []string // where it was found
	InUse    []string // editors that currently use it
	Original Palette
	Issues   []string // hard-to-read tokens of Original
	Improved Palette
	Unfixed  []string // tokens still hard to read in Improved
	Replaces string   // name of the saved theme an import would overwrite, or ""
}
func DefaultVSCodeEditors() []VSCodeEditor
func ScanVSCodeThemes(ctx context.Context, editors []VSCodeEditor) (themes []VSCodeTheme, skipped int)
func OpenVSCodeTheme(path string) (VSCodeTheme, error)
```

- [ ] **Step 1: Write the failing tests**, building extension folders under `t.TempDir()`:

```go
func TestScanVSCodeThemesInUseByID(t *testing.T)      // manifest id "Dark+", label "%k%", package.nls.json k = "Dark Plus"; settings name "Dark+": Name "Dark Plus", InUse ["VS Code"]
func TestScanVSCodeThemesInUseByLabel(t *testing.T)   // no id; settings.json has comments and a trailing comma
func TestScanVSCodeThemesOrder(t *testing.T)          // in use first, in editor order; the rest by case-insensitive name
func TestScanVSCodeThemesMergesDuplicates(t *testing.T) // same name and palette in two editors, used in the second: one entry, both Editors, InUse has the second
func TestScanVSCodeThemesKeepsDifferentVersions(t *testing.T) // same name, different colors: two entries
func TestScanVSCodeThemesSkips(t *testing.T)          // broken theme: skipped == 1; broken package.json, missing folder, folder listed in .obsolete: ignored
func TestScanVSCodeThemesSymlinkedExtension(t *testing.T) // extension folder is a symlink: theme listed
func TestScanVSCodeThemesCanceled(t *testing.T)       // canceled ctx returns promptly with no themes
func TestOpenVSCodeTheme(t *testing.T)                // Name from "name", else the file name without ".json" and "-color-theme"; include beside the file works; a missing file returns an error
```

- [ ] **Step 2: Run** `go test -tags novulkan -count=1 -run VSCodeTheme ./internal/config/`. Expected: FAIL, undefined.
- [ ] **Step 3: Implement.** Resolve a symlinked extension folder before opening it with `os.OpenRoot`; files inside must stay in that folder. Two themes are duplicates when their names and `Original` palettes are equal. Compute `Issues`, `Improved` and `Unfixed` after merging. Leave `Replaces` empty.

  Linux paths, skipping those that do not exist:

| Name | Extension folders | Settings, under `os.UserConfigDir()` |
| --- | --- | --- |
| `VS Code` | `~/.vscode/extensions`, `/usr/share/code/resources/app/extensions`, `/opt/visual-studio-code/resources/app/extensions` | `Code/User/settings.json` |
| `VS Code OSS` | `~/.vscode-oss/extensions`, `/usr/lib/code/extensions` | `Code - OSS/User/settings.json` |
| `Cursor` | `~/.cursor/extensions`, `/usr/share/cursor/resources/app/extensions` | `Cursor/User/settings.json` |

  `vscode_paths_other.go` (`//go:build !linux`) returns nil.
- [ ] **Step 4: Run** the package tests, and `GOOS=windows go vet ./internal/config/`. Expected: PASS and no output.
- [ ] **Step 5: Commit** `feat(config): find installed VS Code themes`

### Task 5: Save and controller state

**Files:** Create `internal/config/vscode_save.go`, `vscode_save_test.go`, `internal/app/theme_import.go`, `theme_import_test.go`. Modify `internal/config/config.go` (`Save`), `internal/app/app.go` (fields, `StateSnapshot`), `cmd/ayra-ide/main.go`.

**Interfaces**
- Consumes: Task 4.
- Produces in `config`:

```go
func writeFileAtomic(path string, data []byte) error // taken from Save, which now calls it
func VSCodeThemeID(name string) string
func SavedThemeName(id, themesDir string) string // display name of a saved theme file, or ""
func SaveVSCodeTheme(themesDir, name string, p Palette) (id string, err error)
```

- Produces in `app`:

```go
type ThemeImportState struct {
	Busy    bool
	Themes  []config.VSCodeTheme // shared; never modified after publishing
	Opened  int    // index in Themes of the last file opened, or -1
	Skipped int
	Err     string
	Version uint64 // changes when Themes changes
	Saved   uint64 // counts successful imports
}
func (c *Controller) SetVSCodeEditors(editors []config.VSCodeEditor)
func (c *Controller) ScanVSCodeThemes()
func (c *Controller) OpenVSCodeTheme(path string)
func (c *Controller) ImportVSCodeTheme(t config.VSCodeTheme, improved bool)
```

  `StateSnapshot` gains `ThemeImport ThemeImportState`.

`VSCodeThemeID`: lowercase; `+` becomes `plus`; each run of other characters outside `a-z0-9` becomes one `-`; trim `-`; cut to 56 bytes; prefix `vscode-`. If nothing is left, use the first 8 hex digits of the name's SHA-256.

- [ ] **Step 1: Write the failing config tests**

```go
func TestVSCodeThemeID(t *testing.T) // "Tokyo Night" -> vscode-tokyo-night; "Dark+" -> vscode-darkplus; "Noctokai Nácar" -> vscode-noctokai-n-car; "夜" -> vscode- plus 8 hex digits; "../x" -> vscode-x
func TestSaveVSCodeThemeRoundTrip(t *testing.T) // for a dark and a light palette with odd names: ResolvePalette with the returned id gives no warnings and an equal palette once ID and Name are set
func TestSaveVSCodeThemeErrors(t *testing.T)    // empty themesDir, and a themesDir that is a file: error
```

- [ ] **Step 2: Write the failing app tests**

```go
func TestScanVSCodeThemesPublishes(t *testing.T)     // Busy, then Themes; Replaces is set for a theme already saved
func TestScanVSCodeThemesDropsStale(t *testing.T)    // only the newest of two overlapping scans is published
func TestOpenVSCodeThemeAppends(t *testing.T)        // Opened points at the new entry; a bad path sets Err and keeps Themes; "~/" is expanded; opening during a scan keeps both results
func TestImportVSCodeThemeActivates(t *testing.T)    // Config.Theme is the id; improved=true saves Improved; Saved increases by 1
func TestImportVSCodeThemeOverActive(t *testing.T)   // importing the same name with other colors changes ConfigVersion and the resolved palette
func TestImportVSCodeThemeFailure(t *testing.T)      // Err set, Config.Theme and Saved unchanged
func TestThemeImportAfterClose(t *testing.T)         // each method is a no-op
```

- [ ] **Step 3: Run** `go test -tags novulkan -count=1 -run 'VSCode|ThemeImport' ./internal/config/ ./internal/app/`. Expected: FAIL, undefined.
- [ ] **Step 4: Implement.** Write all 29 tokens and no `base`. Check `closed` under `mu` before `wg.Go`, as `UpdateConfigDeferred` does. Pass `baseCtx` to the scan, and drop stale scans with a counter. A scan clears earlier opened files and `Err`. Publish new slices instead of appending to shared ones. Import saves first and only then calls `UpdateConfig`. In `main.go`, call `ctrl.SetVSCodeEditors(config.DefaultVSCodeEditors())` beside `SetSessionPath`.
- [ ] **Step 5: Run** both packages with `-race`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(app): scan, open and import VS Code themes`

### Task 6: Dialog, command and documentation

**Files:** Create `internal/ui/panels/theme_import.go`, `theme_import_test.go`. Modify `internal/ui/panels/settings.go`, `shell.go`, `internal/app/commands.go`, `docs/theming.md`, `docs/shortcuts.md`, `CHANGELOG.md`.

**Interfaces**
- Consumes: Task 5.
- Produces: `CmdImportVSCodeTheme CommandID = "settings.importVSCodeTheme"`, titled `Import VS Code Theme…`, no default key; and

```go
type themeImportDialog struct{ /* controls, selection, cached previews */ }
func (d *themeImportDialog) Open(ctrl *app.Controller) // resets state and starts a scan
func (d *themeImportDialog) IsOpen() bool
func (d *themeImportDialog) Close()
func (d *themeImportDialog) dismissPopup() bool
func (d *themeImportDialog) handleActions(gtx layout.Context, ctrl *app.Controller, snap app.StateSnapshot) bool
func (d *themeImportDialog) Layout(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions
```

**Exact text**

| Where | Text |
| --- | --- |
| Settings button and dialog title | `Import VS Code Theme…` / `Import VS Code Theme` |
| List entry | `<name> (<editors, comma separated>)`, plus ` · in use` |
| Path field hint, its button | `Path to a theme .json file`, `Open` |
| Previews | `Original`, `Improved contrast` |
| Issues | `Hard to read: <token names>` |
| No issues | `All colors are easy to read.` |
| Unfixed, when improving | `Still hard to read: <token names>` |
| Toggle | `Improve contrast` with `ON` / `OFF` |
| Buttons | `Cancel`; `Import`, or `Replace "<Replaces>"` |
| Scanning / none found | `Looking for themes…` / `No VS Code themes found. Open a theme file instead.` |
| Skipped | `<n> themes could not be read.` (`1 theme could not be read.`) |
| High contrast on | `High Contrast Mode is on, so this theme will not show until you turn it off.` |
| Overrides set | `Your custom colors still apply on top of this theme.` |

- [ ] **Step 1: Write the failing tests** with `newTestShell` (give it a themes folder option) and fixture editors:

```go
func TestThemeImportOpensFromSettingsAndPalette(t *testing.T)
func TestThemeImportPreselectsThemeInUse(t *testing.T)
func TestThemeImportCancelChangesNothing(t *testing.T)     // Cancel and Escape: same config, no file written
func TestThemeImportEscapeOrder(t *testing.T)              // open list, then the dialog, then Settings
func TestThemeImportHidesImproveWhenReadable(t *testing.T) // no toggle and no second preview
func TestThemeImportImproved(t *testing.T)                 // toggle ON then Import: saved comment equals Improved.Comment
func TestThemeImportListsNewTheme(t *testing.T)            // dialog closes and Settings shows the imported name as Active Theme
func TestThemeImportShowsError(t *testing.T)               // failed save: dialog stays open with the message
func TestThemeImportNotes(t *testing.T)                    // High Contrast and overrides text
func TestThemeImportKeyboardOnly(t *testing.T)             // Tab reaches every control; Enter on Import works
func TestThemeImportSmallWindowLargeScale(t *testing.T)    // 800x600 at maximum ui_scale: Import and Cancel bounds are inside the window and do not overlap
func TestThemeImportBlocksUnderlyingInput(t *testing.T)    // Settings controls and shortcuts do not act under the dialog
```

- [ ] **Step 2: Run** `go test -tags novulkan -count=1 -run ThemeImport ./internal/ui/panels/`. Expected: FAIL.
- [ ] **Step 3: Implement the dialog.** Follow the scrim and panel code in `unsaved.go`. The body scrolls and the button row stays fixed below it. Place previews side by side, or stacked when each would be narrower than 260 dp.

  Preview sample, tokenized as NASM with `lang.TokenizeX86`:

```asm
section .text        ; directive
_start:
    mov rax, 60      ; exit
    lea rsi, [msg]
    syscall
msg: db "Hi", 10
```

  Draw line numbers, a breakpoint dot on `_start:`, the active line on `mov`, the current instruction on `lea`, and a selection on `"Hi"`. Below it, on `panel_bg`, draw `RAX 0x3c` in `reg_changed`, `RBX 0x0` in `text`, a set `ZF`, a clear `CF`, and `text_muted` text on a `header_bg` strip. Use a copy of the theme with its `Palette` replaced, as `dimmedTheme` does. Tokenize once, and rebuild the preview themes and option list only when `ThemeImport.Version`, the selection or the base theme changes. Previews take no input and are not focusable.
- [ ] **Step 4: Connect it to the shell.** Handle the dialog before Settings in `Layout`, the action step, the Escape switch and the `dispatch` guard; add it to `modalOpen`; do not run Settings' `handleActions` while it is open. Unsaved and binary prompts still come first. Settings gets an `onImport func()` field. When `Saved` increases, close the dialog and set the Settings theme list to nil.
- [ ] **Step 5: Document.** Add the command to the `docs/shortcuts.md` table (checked by `TestShortcutsDocMatchesTable`). Add "Importing a VS Code theme" to `docs/theming.md`: where themes are found, what Improve contrast does, where the file is saved, that importing again replaces it, and what is not supported. Add a `CHANGELOG.md` entry under `[Unreleased]` > Added.
- [ ] **Step 6: Run**, in parallel, `go test -tags novulkan -count=1 ./internal/ui/...` and `go test -tags novulkan -count=1 ./internal/app/ ./internal/config/`. Expected: PASS.
- [ ] **Step 7: Commit** `feat(ui): import VS Code themes from Settings`

### Task 7: System file dialog

**Prerequisite:** `internal/filedialog` is committed on `main`. On 2026-12-27 it exists only as uncommitted work in the main checkout. Do not copy it. If it is still uncommitted, stop here, report that **Open** works by typed path only, and leave this task open.

**Files:** Modify `internal/ui/panels/theme_import.go`, `theme_import_test.go`, `harness_test.go`.

**Interfaces — Consumes:** `filedialog.Pick(ctx context.Context, req filedialog.Request) (string, error)`, `filedialog.OpenFile`, `filedialog.ErrCanceled`.

- [ ] **Step 1:** Merge `main` into this branch and run the tests of the packages that changed. Expected: PASS.
- [ ] **Step 2: Write the failing tests**, replacing the picker through the same test hook the explorer uses after the merge:

```go
func TestThemeImportOpenFile(t *testing.T)         // the request is {Mode: OpenFile, Title: "Open VS Code Theme"}; the chosen file becomes the selection
func TestThemeImportOpenFileCanceled(t *testing.T) // no error shown, selection unchanged
func TestThemeImportOpenFileMissing(t *testing.T)  // other errors are shown and the path field still works
```

- [ ] **Step 3: Run them.** Expected: FAIL.
- [ ] **Step 4: Implement** an `Open file…` button beside the theme list. Run the picker in a goroutine that ends when the shell closes, and allow one at a time. Ignore the answer if the dialog was closed meanwhile.
- [ ] **Step 5: Run** `go test -race -tags novulkan -count=1 -run ThemeImport ./internal/ui/panels/`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(ui): choose a VS Code theme file with the system dialog`

### Task 8: Check with real themes

- [ ] **Step 1:** Write a throwaway program in the session scratchpad that prints, for `ScanVSCodeThemes(ctx, DefaultVSCodeEditors())`, the total time, `skipped`, and each theme's name, editors, in-use marks, `Dark`, `Issues` and `Unfixed`. Expected on this machine: Noctokai Darkest Purple, Money Gazer Dark and Omarchy come first in that order; Tokyo Night Light has `Dark` false; Monokai is present. Explain every skipped theme and fix any that VS Code can load, with a test.
- [ ] **Step 2:** If the scan takes more than 2 seconds, compute `Improved` only for the selected theme, in the background.
- [ ] **Step 3:** Run the app with a temporary `XDG_CONFIG_HOME`. Point `VS Code`'s settings at a copy, because that variable also moves the settings lookup. Import one dark and one light theme, with and without Improve contrast, and compare screenshots with the previews.
- [ ] **Step 4:** Run `make ci`. Expected: PASS. Run its slow parts in parallel where they do not depend on each other.
- [ ] **Step 5:** Record any remaining shortcut in `docs/tech-debt.md` and commit.
