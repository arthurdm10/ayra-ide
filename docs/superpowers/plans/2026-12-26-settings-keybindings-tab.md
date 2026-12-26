# Settings Tabs and Keybindings Editor Implementation Plan

## Goal

Settings gets a column of tabs on its left side: **Appearance**, **Colors**, **Fonts** and **Keybindings**. The Keybindings tab lists every command with its shortcut and lets the user record a new one. Custom shortcuts are saved in `config.json` on top of the chosen preset and take effect on the next frame.

Done means: a user can open Settings → Keybindings, click the key beside "Step Over", press `Ctrl+J`, and step with `Ctrl+J` right away and after a restart, without editing a file.

```
┌ Settings ───────────────────────────── [Reset Defaults] [Close] ┐
├─────────────┬───────────────────────────────────────────────────┤
│ Appearance  │ Keymap Preset                        [VS Code  ▾] │
│ Colors      │ [Search commands                                ] │
│ Fonts       │ ───────────────────────────────────────────────── │
│▌Keybindings▐│ Run                                     [Ctrl+F5] │
│             │ Step Over (ni)                 [Reset]  [Ctrl+J ] │
│             │ Step Into (si)                    [Press a key… ] │
│             │ Step Out                              [Shift+F11] │
│             │   F5 is used by Start Debugging  [Replace][Cancel]│
└─────────────┴───────────────────────────────────────────────────┘
```

## Context

**Settings screen.** `SettingsModal` (`internal/ui/panels/settings.go:41`) is one scrolling page. `layoutDialog` (`:366`) draws a 760×640 dp dialog; `layoutBody` (`:444`) builds one slice of rows for all three sections, then theme warnings. `handleActions` (`:181`) drains every control, and runs twice per frame: from `Shell.Layout` (`shell.go:537`) and from `SettingsModal.Layout` (`:149`). Dropdown lists need the free space around their row (`measureRooms`, `:652`).

**Shortcuts.** `commands` (`internal/app/commands.go:120`) holds each command's VS Code key. `Bindings(preset)` and `KeyFor(preset, id)` (`internal/app/keymaps.go:63`, `:83`) apply the JetBrains differences and the GDB panel letters. `commandKeymap` (`internal/ui/panels/keymap.go:71`) turns them into Gio filters and **panics on a malformed key**, which is safe only while keys are built in. `syncTheme` rebuilds the tables only when the preset changes (`shell.go:770`).

**Production callers of `KeyFor` / the preset:** `keymap.go:109` (`keyLabel`), `palette.go:237`, `shell.go:436`, `:661`, `:770`.

**Key routing.** `handleShortcuts` (`shell.go:783`) runs before any modal widget is laid out, so it receives keys first. Therefore recording must happen there, not in a widget inside Settings. In Gio v0.10.3 a `key.Filter` with an empty `Name` matches every key except a bare `Tab` / `Shift+Tab`, which need a filter that names them (`io/key/key.go:25`, `io/input/key.go:264`, `app/window.go:690`). Modifiers must be allowed through `Optional`.

**Keys owned by text fields.** gvcode (`commands.go:80-305`) and Gio's `widget.Editor` (`editor.go:377-396`) take `Ctrl+A/C/V/X/Z`, and arrows, `Home`, `End`, `Backspace` and `Delete` with Ctrl or Shift. Program Input takes `Ctrl+D` (`console.go:212`). The current list of reserved chords exists only in a test (`internal/app/keymaps_test.go:17`).

**Config.** `Config.Clone` (`config.go:216`) must copy every map: `UpdateConfig` edits a clone while the UI holds the previous snapshot. `internal/config` cannot import `internal/app`, so it cannot check command IDs or chords.

## Decisions

1. (user) Shortcuts are editable, not only listed.
2. (user) Four tabs: Appearance, Colors, Fonts, Keybindings. The Keymap Preset dropdown moves to Keybindings.
3. (default) Storage is `"keybindings": {"debug.stepOver": "Ctrl+J", "run.run": ""}`. An empty string means "no key". Only differences from the preset are stored, and the field is omitted when empty, so older configs need no migration.
4. (default) One set of custom keys applies on top of any preset, as in VS Code. Switching preset keeps them.
5. (default) **A custom key beats a preset key.** If Step Over is given `F5`, Continue loses `F5` without a second entry in the config, and gets it back when Step Over changes again.
6. (default) A chord already in use is never taken silently: the row names the other command and offers **Replace** and **Cancel**.
7. (default) While recording, `Escape` cancels and `Backspace` removes the key. Neither can be recorded without modifiers.
8. (default) A recorded chord is applied when its key is **released**. Otherwise key repeat would reach the dispatcher after recording ends: holding `Ctrl+,` would close Settings, and holding `Escape` would cancel and then close it.
9. (default) A shortcut needs Ctrl or Alt, or must be a function key. Chords owned by text fields are refused with a reason. Both rules also apply to a hand-edited file.
10. (default) A bad entry in `config.json` never blocks startup: the command keeps its preset key, and the Keybindings tab shows a warning.
11. (default) **Reset Defaults** keeps resetting everything, so it also clears custom keys.
12. (default) The dialog grows from 760 to 860 dp to make room for the tab column; it still shrinks to fit small windows.

## Global constraints

- `internal/app` and `internal/config` stay free of Gio imports.
- Colors come from `ResolvedTheme`, fonts from `SectionMenu` / `SectionConsole`. The selected tab is not marked by color alone.
- Resolve the keymap when the config changes, never per frame. Refilter commands only when the query changes.
- Run the `use-modern-go` skill before editing `.go` files (Go 1.27.5). No comments starting with `ponytail:`.
- Tests use testify. Write each task's tests first and see them fail.
- Work on branch `worktree-settings-keybindings-tab`. Commit after each task only if the user has asked for commits.

## Steps

### 1. Store custom keys in the config

Files: `internal/config/config.go`, `internal/config/config_test.go`

- Add to `Config`, after `KeymapPreset`:
  ```go
  // Keybindings maps command IDs to chords that replace the preset's key; ""
  // removes the key. internal/app validates them, because this package does
  // not know the commands.
  Keybindings map[string]string `json:"keybindings,omitempty"`
  ```
- `Clone`: add `out.Keybindings = maps.Clone(c.Keybindings)` and update its doc comment.
- Tests: save and load round-trip, including an `""` value; editing a clone leaves the original unchanged; the default config still omits the field.

Run: `go test -tags novulkan ./internal/config`

### 2. Validate chords in the headless core

Files: `internal/app/chord.go` (new), `internal/app/chord_test.go` (new), `internal/app/keymaps_test.go`

- `func ValidateChord(s string) (string, error)` returns the canonical form (`"shift+ctrl+f5"` → `"Ctrl+Shift+F5"`), or an error worded for the user:
  - Modifiers: `Ctrl`, `Shift`, `Alt`, in any order and case. Output order is Ctrl, Shift, Alt, as `Command.Key` documents.
  - Key: one printable character (letters upper-cased), `F1`–`F12`, or `Enter`, `Tab`, `Space`, `Left`, `Right`, `Up`, `Down`, `Home`, `End`, `PageUp`, `PageDown`, `Backspace`, `Delete`. A final `+` is the plus key, so `Ctrl++` is valid.
  - Neither Ctrl nor Alt, and not a function key: `"needs Ctrl or Alt"`.
  - Reserved: `"used for text editing"` or `"reserved by the system"`.
- Reserved chords, moved out of the test:
  - `Ctrl+A/C/V/X/Y/Z`, `Ctrl+Shift+Z`, `Ctrl+D`, `Ctrl+Space`
  - arrows, `Home`, `End`, `Backspace` and `Delete` without Alt
  - `Ctrl+Alt+F1`–`F12`
- Replace `reservedChords()` in `keymaps_test.go`: every key in every preset, except panel-only letters, must pass `ValidateChord` and already be canonical.
- Tests: a table of valid, reordered, malformed and reserved chords. Include `Ctrl+PageUp` and `Alt+Left` (allowed) and `Ctrl+Left` (refused).

Run: `go test -tags novulkan ./internal/app -run 'Chord|Preset'`

### 3. Resolve preset plus custom keys into one keymap

Files: `internal/app/keymaps.go`, `internal/app/keymaps_test.go`, `internal/app/commands_test.go`

- Add an immutable value:
  ```go
  // Keymap is a preset with the user's own keys applied.
  type Keymap struct {
      Preset   string
      Warnings []string // entries of config.json that were ignored
      bindings []Binding
      keys     map[CommandID]string
  }

  func ResolveKeymap(preset string, custom map[string]string) Keymap
  func (k Keymap) Bindings() []Binding
  func (k Keymap) KeyFor(id CommandID) string
  func (k Keymap) Owner(chord string) (CommandID, bool) // ignores panel-only letters
  ```
- `ResolveKeymap`, in command-table order:
  1. Collect valid custom entries. An invalid chord adds a warning and keeps the preset key. If two entries use the same chord, the first command wins; the second has no key and adds a warning.
  2. Give every other command its preset key, unless a custom entry took that chord.
  3. Append the GDB letters for the `gdb` preset.
  4. Warn about unknown command IDs, sorted so the order is stable.
- Export `PresetKey(preset string, id CommandID) string`. It replaces the package function `KeyFor`; `commands_test.go:55` uses it to check `docs/shortcuts.md`.
- Keep `Bindings(preset)` as the preset-only list, used by step 2 and existing tests.
- Add the edit operation, so the rules are tested without a UI:
  ```go
  // Rebind returns custom with id bound to chord ("" for no key). It drops any
  // other custom entry for that chord, and drops id's own entry when chord is
  // what the preset already gives it.
  func Rebind(custom map[string]string, preset string, id CommandID, chord string) map[string]string
  ```
- Tests:
  - A custom key takes a preset key from its owner, and removing it gives the key back.
  - `""` unbinds a command.
  - `Rebind` to the preset key leaves no entry.
  - `Rebind` over another command's custom key removes that entry.
  - Invalid, duplicate and unknown entries produce the expected warnings.
  - `ResolveKeymap(p, nil).Bindings()` equals `Bindings(p)` for every preset.
  - `Rebind` does not change its input map.

Run: `go test -tags novulkan ./internal/app`

### 4. Use the resolved keymap in the window

Files: `internal/ui/panels/keymap.go`, `shell.go`, `palette.go`, `console.go`, `internal/app/app.go`, `keymap_test.go`, `keymap_routing_test.go`, `trace_test.go`

- `Shell`: replace `keymapPreset string` (`shell.go:291`) with `keymap app.Keymap` and `customKeys map[string]string`.
- `applyKeymap(preset string, custom map[string]string)` resolves the keymap, rebuilds the filters and sets `s.settings.keymap = s.keymap`. Update `shell.go:436` and `trace_test.go:62`.
- `syncTheme` (`shell.go:770`): also rebuild when `!maps.Equal(snap.Config.Keybindings, s.customKeys)`. This stays behind the existing config-version check, so it does not run every frame.
- `commandKeymap(km app.Keymap, panelTags)` iterates `km.Bindings()`. Its panic remains correct because `ResolveKeymap` only returns valid chords.
- `parseKey`: replace the four `if rest == …` cases with one name table that also covers `Up`, `Down`, `Home`, `End`, `PageUp`, `PageDown`, `Backspace` and `Delete`. Add the inverse, `chordOf(name key.Name, mods key.Modifiers) string`, on the same table; it maps both Enter keys to `Enter`.
- Explorer prompt: `tabCommands` excludes the tab commands by ID because the prompt edits text with `Ctrl+W`, `Ctrl+N` and `Ctrl+Tab`. Also exclude those chords by key, so another command bound to `Ctrl+W` cannot take it from the prompt.
- `CommandPalette.Layout`, `layoutDialog` and `layoutRow` take `app.Keymap` instead of the preset name.
- Two messages name fixed keys and would become wrong: `console.go:253` ("press Shift+F12") uses `s.keymap.KeyFor(app.CmdFindReferences)` and leaves the key out when there is none. `app.go:834` ("press Stop (Shift+F5)") becomes "press Stop".
- Tests:
  - `chordOf` followed by `parseKey` gives back every named key.
  - Changing `Keybindings` at runtime moves Step Over from `F10` to `Ctrl+J`, and `keyLabel` shows it (extend the pattern of `TestPresetSwitchRebindsAtRuntime`).
  - A command bound to `Ctrl+W` does not fire while an explorer prompt is open.

Run: `go test -tags novulkan ./internal/app ./internal/ui/panels`

### 5. Split Settings into tabs on the left

Files: `internal/ui/panels/settings.go`, `internal/ui/components/primitives.go`, `settings_dropdown_test.go`, `keymap_routing_test.go`, `shell_test.go`

- Add `components.NavItem(gtx, th, sec, btn, label, selected)`: a full-width, left-aligned item built on `compactButtonFrame`, so hover and the focus ring match other buttons. The selected item is filled, uses bold text, and reports itself as selected to accessibility tools.
- `SettingsModal`: add `tab settingsTab` and `tabBtns [4]widget.Clickable`. The tab is remembered while the app runs and starts on Appearance.
- `layoutDialog`: below the header, lay out horizontally the tab column (`min(150 dp, a quarter of the dialog)`), a `VDivider`, and the page. Change the width to 860 dp.
- Split `layoutBody` into `appearanceRows`, `colorRows` and `fontRows`. Move the code without changing the rows, except that the Keymap Preset row moves to the Keybindings page, which holds only that row until step 6. The list, `measureRooms` and the warnings footer stay shared by these pages.
- `selectTab`: close an open dropdown, stop recording, move the list to the top and clear `rowRoom`, whose measurements belong to the previous page.
- `handleActions` keeps draining every control, whichever tab is shown. Hidden controls get no clicks, and existing tests call `.Click()` on them directly.
- Update existing tests:

  | Test | Change |
  | --- | --- |
  | `TestDropdownAtBottomStaysInWindow` | Use Fonts. Require the list to open upward only at scale 2.5, because the shorter page leaves room below at 1 and 1.5. Keep the in-window check at every scale. |
  | `TestDropdownKeepsUnlistedValue` | Use Fonts. |
  | `TestDropdownLongListKeepsHighlightVisible` | Use Colors. |
  | `TestDropdownClickRow`, `TestSettingsSelectsKeymapPreset` | Use Keybindings. |
  | `TestDropdownOutsideInputDoesNotReachSettings` | Use Fonts at scale 2.5. On a page too short to scroll, the test would pass without checking anything. |
  | The theme rendering loop at `shell_test.go:117` | Render all four tabs in each theme. |

- New tests: clicking each tab shows its page and hides the others; `Tab` then `Enter` selects a tab; switching tabs closes an open dropdown; all four tab labels are inside the window at scales 1, 1.5 and 2.5.

Run: `go test -tags novulkan ./internal/ui/...`

### 6. Build the Keybindings page

Files: `internal/ui/panels/settings_keys.go` (new), `settings_keys_test.go` (new), `settings.go`, `shell.go`

- State on `SettingsModal`:
  - `keymap app.Keymap`
  - `keySearch widget.Editor`, its last query and the matching commands
  - `keyList widget.List`
  - `keyRows map[app.CommandID]*keyRow`, each with `change` and `reset` buttons, created once
  - `recording app.CommandID`, the chord being held, and `keyErr`
  - `conflict{id, owner app.CommandID; chord string}` with its two buttons
- Layout: Keymap Preset and the search field stay in place above a scrolling list. The preset dropdown's `Room.Below` is the page height minus its row height. Filter with `app.FilterCommands`.
- Each row shows the title and its key, or `—`, as the button that starts recording. **Reset** appears only when the key differs from `PresetKey`; this includes a command whose key was taken by another. Refused chords and conflicts appear under the row they concern. `keymap.Warnings` come last in the list.
- Recording, in `handleShortcuts` before the normal filters:
  ```go
  if s.settings.recordingKey() && snap.Unsaved == nil && snap.BinaryConfirm == "" {
      return s.settings.recordKey(gtx, s.ctrl)
  }
  ```
  `recordKey` reads events with two filters, `{Optional: allMods}` and `{Name: key.NameTab, Optional: allMods}`:
  1. Ignore presses of Ctrl, Shift, Alt, Super and Command alone.
  2. On press, remember the chord. On release of that key, act on it.
  3. `Escape` cancels. `Backspace` without modifiers binds `""`.
  4. A chord with Super or Command is refused.
  5. Otherwise run `ValidateChord`. On error, show the reason and keep recording.
  6. If `keymap.Owner` is another command, stop recording, open the conflict and focus **Replace**. Otherwise save.
- Starting to record issues `op.InvalidateCmd`, because Gio applies the new filters from the next frame. It also issues `key.FocusCmd` for the row's button: a click does not move focus in Gio, which is why `Dropdown` does the same (`dropdown.go:101`).
- Recording stops if its button loses focus after having had it, so clicking the search field and typing works normally. The "had it" part matters: the button may not be focused yet on the first frame.
- **Reset** goes through the same path with the preset key, so it asks before taking the key back from another command. If the preset has no key, it only removes the entry.
- Saving is `ctrl.UpdateConfig` with `c.Keybindings = app.Rebind(…)`.
- Rename `closeDropdown` to `dismissPopup` and let it close a conflict too, so `Escape` closes the conflict before Settings (`shell.go:829`).
- Tests, through `testShell` with real key events:
  - Record `Ctrl+J` for Step Over: it is saved in the file, and pressing it after closing Settings steps.
  - Holding `Ctrl+,` while recording does not close Settings.
  - `Escape` cancels and leaves Settings open. `Backspace` removes the key.
  - `Ctrl+C` and a plain `J` are refused with a message.
  - Conflict: Cancel changes nothing; Replace moves the key, and the previous owner shows `—` and **Reset**.
  - No command runs while recording, including `F5`.
  - Everything can be done from the keyboard: reach the row, press `Enter`, record, confirm Replace with `Enter`.
  - Search narrows the list. Warnings from a bad config are shown.
  - Reset Defaults clears custom keys.

Run: `go test -tags novulkan ./internal/ui/panels`

### 7. Documentation

- `docs/configuration.md`: add `keybindings` (format, `""`, precedence over the preset, reserved chords, what happens to bad entries). Update the Keymap section, the Live Settings Modal section with the four tabs, and the note at line 18 about optional fields.
- `docs/shortcuts.md`: say that the tables list preset defaults, how to change a key, and which keys act while recording. Fix the reference to Settings (`Keymap`).
- `docs/tech-debt.md`: in the `Ctrl+Shift+=` entry, note that a user can now bind that chord instead of `Ctrl+=`, but still not both.
- `CHANGELOG.md`, under `[Unreleased]`: the Keybindings tab (Added) and Settings split into tabs (Changed).

## Verification

```bash
make build vet lint
go test -tags novulkan ./internal/config ./internal/app ./internal/ui/...
make test-fast RACE=1
```

`make gdb-matrix` is not needed: `internal/debug` and `internal/headless` do not change.

Then, in the running app (set `XDG_CONFIG_HOME` to a scratch directory so the real config is untouched):

1. Open each tab at 100% and 250% scale, in a dark, a light and a high-contrast theme. Compare with the sketch above.
2. Record `Ctrl+J` for Step Over. Check the toolbar label and the Command Palette, debug with it, restart and debug again.
3. Record `F5` for Step Over, choose Replace, then use Reset on Start Debugging.
4. Put `"run.run": "Q"` in `config.json` and start: typing `q` in the editor works, and the tab shows the warning.
5. Repeat step 2 without the mouse.

Synthetic test events cannot prove that Wayland and X11 report every chord as expected, so step 2 is required.

## Risks

| Risk | How the plan handles it |
| --- | --- |
| A key from the config reaches the panic in `commandKeymap` | Only `ResolveKeymap` supplies keys, and it drops invalid ones (step 3); tested with a bad config. |
| A custom key blocks typing | `ValidateChord` refuses plain characters and text-editing chords, in the UI and in the file. |
| A recorded chord also runs its command | Recording returns before the normal filters, and acts on release; tested with `F5` and a held `Ctrl+,`. |
| The user removes the key for Settings or the palette | The **Settings** toolbar button always works, and Reset is there. |
| The release event is lost when the window loses focus | Recording stays active; `Escape` or another chord ends it. |
| The snapshot shares a map with the live config | `Clone` copies it and `Rebind` returns a new map; covered by tests and `-race`. |
| Splitting the page breaks dropdown placement | `rowRoom` is cleared on tab change; existing dropdown tests run on the new pages. |
| Lessons and docs name the default keys | Already true for the JetBrains preset. The docs will say they list defaults. |

## Out of scope

- Several chords per command, and two-step chords such as `Ctrl+K Ctrl+S`.
- Editing the GDB preset's panel letters or contextual keys such as arrows in a listing.
- Different custom keys per preset or per workspace; importing and exporting keymaps.
- Searching the list by key. The conflict message already says who owns a chord.
- A button that resets only the shortcuts. **Reset** works per command; add one if that proves tedious.
