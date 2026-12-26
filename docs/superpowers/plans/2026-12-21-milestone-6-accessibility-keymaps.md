# Milestone 6 — Accessibility Completion & Keymap Presets Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Finish V1 accessibility: `ui_scale` scales the whole layout, persisted zoom keys, a steady caret under `reduce_motion`, a CVD-safe theme, keyboard focus for every panel (cycle, direct focus, `Esc` back), `dim_unfocused`, a Command Palette that reaches every command, and `vscode` / `jetbrains` / `gdb` keymap presets.

**Architecture:** `internal/config` gains three settings and one theme. `internal/app` keeps the command table and gains the preset bindings and the palette filter; both stay pure Go. `internal/ui/theme` scales Gio's `unit.Metric` once. `internal/ui/panels` gives each panel a focus tag, rebuilds its key filters from the active preset, and hosts the palette modal. The caret-blink gate closes without a fork: the steady caret is painted on top of the blinking one.

**Tech Stack:** Go 1.27.5, Gio v0.10.3 (`unit.Metric`, `key.Filter{Focus}`, `key.FocusFilter`, `layout.List.ScrollBy`), gvcode v0.8.2 (`Editor.GutterWidth`, `Editor.TextView().PaintCaret`).

**Spec:** `docs/superpowers/specs/2026-12-20-roadmap-milestones.md` → "Milestone 6: Accessibility Completion & Keymap Presets" (line 138), "Gates" (caret-blink row, line 78), and "Scope Decisions" → accessibility scope (line 17). Architecture: `docs/superpowers/specs/2026-12-20-ayra-ide-architecture-design.md`.

## Global Constraints

- `internal/config`, `internal/app`, `internal/workspace`, `internal/lang`, `internal/toolchain`, `internal/debug`, `internal/pty` MUST NOT import `gioui.org` or `github.com/oligo/gvcode` (AGENTS.md rule 1). Key strings stay plain text (`"Ctrl+Shift+F5"`) in `internal/app`; only `internal/ui/panels/keymap.go` parses them.
- No hardcoded colors or fonts in panels: everything reads `ResolvedTheme.Palette` and the 7 `config.FontSection`s.
- Accessibility scope (spec line 17): low-vision, CVD, visual ergonomics, keyboard-only. Screen readers, TTS and audio cues are out of scope. `README.md` must say plainly: "Gio v0.10.3 forwards its semantic tree only on Android, so a desktop screen reader sees the window as one opaque surface."
- WCAG thresholds (unchanged from M3b): text ≥ 4.5:1, ≥ 7:1 on `high-contrast-*` themes, focus rings and gutter markers ≥ 3:1.
- `ui_scale` bounds stay `[0.75, 2.5]`, default `1.0`, step `0.1`.
- Every command lives in `internal/app/commands.go`, appears in `docs/shortcuts.md`, and `TestShortcutsDocMatchesTable` enforces parity.
- Build and test with `-tags novulkan`. `make ci` (build, vet, `golangci-lint`, `go test -race -count=1`, zero skips) must pass after every task. Modern Go 1.27 idioms (`use-modern-go`).
- Each user-visible change gets a line under `CHANGELOG.md` `[Unreleased]` in the task that makes it. Each exported identifier gets an intent-focused GoDoc comment.
- `config.json` stays schema `version: 1`. The new fields are additive, and a file without them loads with the defaults.

## Rulings (decisions the spec leaves open)

1. **`F6` stays Interrupt (user decision, 2026-12-21).** Panel cycling moves to `Ctrl+F6` / `Ctrl+Shift+F6` in every preset. Task 7 edits the roadmap's M6 bullet to match.
2. **Caret-blink gate closes with an overlay, not a fork.** Neither gvcode nor Gio's `widget.Editor` can switch blinking off: blink runs on unexported `blinkStart`. Freezing `gtx.Now` is ruled out because gvcode's hover delay runs on `gtx.Now`, and a past `InvalidateCmd{At}` makes a redraw busy-loop. Instead, while `reduce_motion` is on:
   - **Code editor:** after `s.editor.Layout`, paint `s.editor.TextView().PaintCaret` again, offset by `s.editor.GutterWidth()`. It draws the same rectangle gvcode draws, so the caret looks steady.
   - **Single-line fields** (`components.TextField`): paint a rectangle at `ed.CaretCoords()` that covers Gio's caret (`±1 dp` wide, from baseline `−1.0 × text px` to `+0.3 × text px`). The steady caret is therefore slightly taller than Gio's. Record this ceiling in `docs/tech-debt.md`.
   - The fork (a `replace` directive adding a blink option) stays the upgrade path.
3. **Animated scrolling needs no change.** Both scroll gestures fling only for `pointer.Touch` or Android (`gioui.org/gesture/gesture.go:289`, `gvcode/internal/gesture/scroll.go:112`). `ScrollToCaret` and Reveal jump without animation. Document this in `docs/configuration.md`.
4. **`ui_scale` is applied once, through the metric.** `uitheme.ScaleMetric` multiplies `PxPerDp` and `PxPerSp` at the top of `Shell.Layout`. `config.EffectiveFontSize` stops multiplying by the scale, so the `[8, 48]` clamp now applies to the unscaled size. Delete every manual multiplier. Zoom keys step `ui_scale` and persist through `Controller.UpdateConfig`. Only `Ctrl+=` zooms in; `Ctrl+Shift+=` (`+`) is not bound (tech-debt entry).
5. **`dim_unfocused` leaves content text alone.** A `Bg` veil over unfocused panels was measured at 0x20–0x40 alpha. The worst dimmed pair (`LineNum` on `EditorBg`) fell to 3.13–3.79:1 on `tokyo-night`, `gruvbox-dark` and `paper-light`, under the 4.5:1 floor. Swapping `Text` for `TextMuted` also fails, at 3.05–3.36:1 on selection and RIP backgrounds. So with `dim_unfocused` on:
   - unfocused panels lay out with a theme copy whose `HeaderBg` is `Bg`, so their header strips recede into the window;
   - the focused panel (the last one that held focus) always gets a `FocusRing` border `focus_ring_width_dp` wide.
   `TestBuiltinThemesMeetContrast` adds "X on Bg" pairs for every header text color, so future themes keep this safe.
6. **CVD verification.** Simulate protanopia, deuteranopia and tritanopia with Machado et al. 2009 matrices at severity 1.0, in linear RGB. These meaning-bearing pairs must stay at CIE76 ΔE ≥ 20 under every simulation:
   - Success/Danger, Warning/Danger, Success/Warning;
   - BreakpointDot vs ActiveRIPBg over EditorBg;
   - FlagOnBg vs FlagOffBg over PanelBg;
   - RegChanged vs Text.
   The theme ID is `cvd-safe-dark` (no `high-contrast-` prefix, so it is held to 4.5:1) and is built from the Okabe–Ito hues. If a pair fails, tune the palette, not the threshold.
7. **Panel focus model.** There are five panels, cycled in this order: Explorer → Editor → Registers → Inspector (whichever of Stack, Memory or Disassembly is shown) → Console. Each non-editor panel has a region tag that takes focus, draws a focus ring, and scrolls its list with `↑ ↓ PgUp PgDn Home End`. `Shell.lastPanel` remembers the last panel known to hold focus, so focus inside a child clickable still counts for cycling and dimming. `Esc` returns focus to the editor when nothing else claims it.
8. **Presets.** Each preset is the VS Code table plus overrides:
   - `jetbrains` replaces keys (table in Task 5).
   - `gdb` keeps the VS Code keys and adds the SingleKey letters `I` (Step Into), `O` (Step Over), `C` (Continue) and `F` (Step Out). The letters are bound with `key.Filter{Focus: tag}` to the Registers and Inspector region tags only, so they never fire while a text field (`memInput`, console input, find bar, palette, editor) has focus (user decision).
   - An unknown preset normalizes to `vscode`.
9. **Palette-only commands.** Every click-only action gets a command with no default key (Task 6 list), and its button routes through `Shell.dispatch`, so a click and the palette run the same code. A command whose key is `""` has no binding, is skipped by key parsing and by the uniqueness checks, and shows `—` in `docs/shortcuts.md`.

## Review Focus

1. **Shortcuts with focus off the editor.** Global keys, such as `Ctrl+=`, `F10` and `Ctrl+S`, must work while any panel region, Program Input or an explorer field has focus. Today's tests press keys only with the editor focused. → `TestGlobalKeysFromEveryFocusTarget` (Task 4) and the exhaustive `TestEveryBindingRoutesFromEveryFocusTarget` (Task 5).
2. **Double scaling after the metric change.** A config saved with `ui_scale: 1.5` must render text at 1.5×, not 2.25×. The scale must also not collapse layout to negative sizes at 2.5× in a 1280×800 window. → `TestEffectiveFontSizeIgnoresUIScale`, `TestEditorRelayoutsOnScaleChange`, `TestShellLaysOutAtScaleExtremes` (Task 2).
3. **SingleKey letters eaten while typing.** With the `gdb` preset, typing `i o c f` into `memInput`, Program Input, the find bar or the editor must insert text and dispatch nothing. → `TestGDBSingleKeysOnlyInPanels` (Task 5).
4. **Stale bindings after a preset switch.** Changing `keymap_preset` at runtime must rebind on the next frame. Under `jetbrains`, `F10` does nothing, `F8` steps, and toolbar labels show the JetBrains keys. → `TestPresetSwitchRebindsAtRuntime` (Task 5).
5. **Legacy `config.json`.** A file written before M6 (no `keymap_preset`, `reduce_motion` or `dim_unfocused`) must load as `vscode`, `false`, `false`. An unknown preset string must not panic the keymap builder. → `TestLoadLegacyConfigDefaultsM6Fields` (Task 5), `TestUnknownPresetFallsBackToVSCode` (Task 5).

---

## File Structure

| File | Change | Responsibility |
| --- | --- | --- |
| `internal/config/config.go`, `config_test.go` | modify | `ReduceMotion`, `DimUnfocused`, `KeymapPreset`, preset constants, `StepUIScale`, unscaled `EffectiveFontSize` |
| `internal/config/theme.go`, `contrast_test.go`, `cvd_test.go` (new) | modify/create | `cvd-safe-dark` palette, dimmed-header contrast pairs, CVD simulation test |
| `internal/ui/theme/resolver.go`, `resolver_test.go` | modify | `ScaleMetric`; `ResolvedTheme.ReduceMotion`, `DimUnfocused` |
| `internal/ui/components/primitives.go`, `primitives_test.go` | modify | steady caret in `TextField`; scale test moves to metric |
| `internal/app/commands.go`, `commands_test.go` | modify | new command IDs; empty-key support |
| `internal/app/keymaps.go`, `keymaps_test.go` (new) | create | `Binding`, `Bindings`, `KeyFor`, JetBrains/GDB tables, conflict test |
| `internal/app/palette.go`, `palette_test.go` (new) | create | `FilterCommands` |
| `internal/ui/panels/keymap.go`, `keymap_test.go` | modify | preset-aware `commandKeymap`, panel-scoped filters, `Shell.keyLabel` |
| `internal/ui/panels/focus.go`, `focus_test.go` (new) | create | `panelID`, `cyclePanel`, region tags, `panelFrame`, list key scrolling, dimming |
| `internal/ui/panels/palette.go`, `palette_test.go` (new) | create | `CommandPalette` modal |
| `internal/ui/panels/shell.go`, `editor.go`, `toolbar.go`, `settings.go`, `gutter.go`, `diag_gutter.go`, `unsaved.go`, `inspector.go`, `console.go`, `explorer.go` | modify | metric scaling, dispatch of new commands, steady caret, Settings rows, removed multipliers, panel frames |
| `docs/shortcuts.md`, `docs/configuration.md`, `docs/theming.md`, `docs/tech-debt.md`, `README.md`, `CHANGELOG.md`, roadmap spec | modify | docs in the same task as the code; milestone close in Task 7 |

Router-driven UI tests reuse `newTestLayoutContext`, `stubToolchainBackend` and `newStubDebugEngine` from `internal/ui/panels/*_test.go`.

---

### Task 1: CVD-safe theme and header contrast pairs

**Files:**
- Modify: `internal/config/theme.go` (theme list, palette, doc comments that say "5"), `internal/config/contrast_test.go`, `internal/config/theme_test.go:359`
- Create: `internal/config/cvd_test.go`
- Docs: `docs/theming.md` (theme table + count), `README.md:12,25,28` ("5 built-in" → 6, list the ID), `CHANGELOG.md`

**Interfaces:**
- Produces: theme ID `"cvd-safe-dark"` (`themeCVDSafeDark`) inserted in `builtinThemeIDs` after `paper-light`; `cvdSafeDarkPalette() Palette` (Name `"CVD Safe Dark"`, `Dark: true`).

- [ ] **Step 1: Write the failing tests** in `cvd_test.go`:

```go
// Machado, Oliveira & Fernandes 2009, severity 1.0, applied to linear RGB.
var cvdMatrices = map[string][3][3]float64{
	"protanopia":   {{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}},
	"deuteranopia": {{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}},
	"tritanopia":   {{1.255528, -0.076749, -0.178779}, {-0.078411, 0.930809, 0.147602}, {0.004733, 0.691367, 0.303900}},
}

func TestSimulateCVDKeepsGrays(t *testing.T) // every matrix maps rgb(0x80,0x80,0x80) to within ±2 per channel

func TestCVDSafeThemeDistinguishable(t *testing.T) {
	// For "cvd-safe-dark", every simulation, each pair below: deltaE76(sim(a), sim(b)) >= 20.
	// Success/Danger, Warning/Danger, Success/Warning (opaque);
	// BreakpointDot vs over(ActiveRIPBg, EditorBg); over(FlagOnBg, PanelBg) vs over(FlagOffBg, PanelBg); RegChanged vs Text.
}
```

Helpers in the same file: `simulateCVD(c color.NRGBA, m [3][3]float64) color.NRGBA` (sRGB → linear → matrix → clamp → sRGB) and `deltaE76(a, b color.NRGBA) float64` (sRGB → XYZ D65 → CIELAB → Euclidean distance).

In `contrast_test.go`, add the dimmed-header pairs to the existing loop at `textMin`: `Text`, `TextMuted`, `Accent`, `Success`, `Warning`, `Danger`, `RegChanged`, `Register`, `Mnemonic`, `Label` on `p.Bg` (Ruling 5). Also add `"cvd-safe-dark"` expectations to the theme tests that count built-ins.

- [ ] **Step 2: Run** `go test -tags novulkan ./internal/config/ -run 'CVD|Contrast|ListThemes'`. Expected: FAIL (`BuiltinPalette("cvd-safe-dark") returned false`).
- [ ] **Step 3: Implement `cvdSafeDarkPalette`.** Use a near-black neutral background, and use Okabe–Ito hues lightened until the contrast test passes: orange `#E69F00`, sky blue `#56B4E9`, bluish green `#009E73`, yellow `#F0E442`, vermillion `#D55E00`, reddish purple `#CC79A7`. Use blue for Success, orange/yellow for Warning, vermillion for Danger. Register it in `BuiltinPalette`.
- [ ] **Step 4: Run** `go test -tags novulkan ./internal/config/`. Expected: PASS (contrast + CVD + existing).
- [ ] **Step 5: Docs.** In `docs/theming.md`, add the theme row and say what was verified (Ruling 6). Update the README counts and the CHANGELOG line: "`cvd-safe-dark` theme verified under protanopia, deuteranopia and tritanopia simulation."
- [ ] **Step 6: Commit** `feat(config): add cvd-safe-dark theme verified under CVD simulation`.

---

### Task 2: `ui_scale` scales layout, persisted zoom

**Files:**
- Modify: `internal/config/config.go:232-240` (`EffectiveFontSize`), add `StepUIScale`; `config_test.go`
- Modify: `internal/ui/theme/resolver.go` (add `ScaleMetric`), `resolver_test.go`
- Modify: `internal/ui/panels/shell.go` (`Layout`, `dispatch`), `settings.go:221-231,354,528,688`, `gutter.go:169-174` + call sites, `diag_gutter.go:154-159` + call sites, `unsaved.go:110`
- Modify: `internal/ui/components/primitives_test.go:359` (`TestPrimitivesRespondToUIScale` scales the metric instead of the config)
- Modify: `internal/app/commands.go`, `docs/shortcuts.md`, `docs/configuration.md`, `CHANGELOG.md`
- Test: `internal/ui/panels/shell_test.go` (or a new `zoom_test.go`)

**Interfaces:**
- Produces: `config.StepUIScale(scale float32, steps int) float32`, which normalizes a non-finite or non-positive scale to 1.0, adds `0.1*steps`, rounds to the 0.1 grid, and clamps to `[0.75, 2.5]`.
- Produces: `uitheme.ScaleMetric(m unit.Metric, scale float32) unit.Metric`, which returns `m` unchanged for a non-finite or non-positive scale.
- Produces: commands `CmdZoomIn "view.zoomIn" "Zoom In" "Ctrl+="`, `CmdZoomOut "view.zoomOut" "Zoom Out" "Ctrl+-"`, `CmdZoomReset "view.zoomReset" "Reset Zoom" "Ctrl+0"`.

- [ ] **Step 1: Write failing tests**
  - `TestStepUIScale` (table): `(1.0,+1)→1.1`, `(1.0,-1)→0.9`, `(2.5,+1)→2.5`, `(0.8,-1)→0.75`, `(NaN,+1)→1.1`, `(1.2,0)→1.2`. Compare with a 1e-6 tolerance.
  - `TestEffectiveFontSizeIgnoresUIScale`: `UIScale=2`, Editor size 14 → `14`; size 60 → `48`; size 4 → `8`.
  - `TestScaleMetric`: `{PxPerDp:1.5, PxPerSp:1.5}` at scale 2 → `{3, 3}`; scale `0` and `NaN` → unchanged.
  - `TestZoomShortcutsPersist`: build a controller with `cfgPath` in `t.TempDir()`, focus the editor, and press `Ctrl+=` twice. Then `Snapshot().Config.Accessibility.UIScale == 1.2` and `config.Load(cfgPath)` gives 1.2. `Ctrl+-` → 1.1. `Ctrl+0` → 1.0.
  - `TestShellLaysOutAtScaleExtremes`: for `UIScale` 0.75 and 2.5, lay out the shell in 1280×800 for three frames with no panic and with `dims.Size == (1280,800)`.
  - `TestEditorRelayoutsOnScaleChange`: put the caret on line 20 of a 40-line buffer and read `s.editor.CaretCoords().Y` at scale 1.0. Then `UpdateConfig(UIScale=2.0)` and run two frames; Y must be 2× (±10%). This catches gvcode keeping text metrics from the old scale.
  - `TestBreakpointGutterWidthFollowsMetric`: the gutter `Layout` width under `ScaleMetric(m, 2)` is within 1 px of twice its width under `m`.
  - Rewrite `TestPrimitivesRespondToUIScale` so it builds `gtx.Metric` with `ScaleMetric(metric, 1.5)` and the theme stays at scale 1.0.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/config/ ./internal/ui/...`. Expected: FAIL (undefined `StepUIScale`, `ScaleMetric`; zoom keys unbound).
- [ ] **Step 3: Implement.**
  - At the top of `Shell.Layout`, after `refreshState`: `gtx.Metric = uitheme.ScaleMetric(gtx.Metric, s.th.UIScale)`.
  - Delete `BreakpointGutter.scale`, `DiagnosticGutter`'s scale helper and the `max(th.UIScale, 1.0)` multipliers in `settings.go` and `unsaved.go`, so plain `unit.Dp` values remain.
  - The Settings scale stepper calls `config.StepUIScale(c.Accessibility.UIScale, ±1)`. Keep `roundStep` only if the focus-ring stepper still uses it.
  - `dispatch`: zoom in/out → `ctrl.UpdateConfig(func(c){ c.Accessibility.UIScale = config.StepUIScale(c.Accessibility.UIScale, ±1) })`; reset → `config.DefaultConfig().Accessibility.UIScale`; return `true`.
  - Add the three rows to `docs/shortcuts.md` in the current format.
- [ ] **Step 4: Run** `go test -race -tags novulkan ./...`. Expected: PASS. Fix the existing gutter, resolver and shell tests that assumed font-size scaling (`resolver_test.go:23-53`, `shell_test.go:56,224,613`). They should now check the unscaled section sizes.
- [ ] **Step 5: Docs.** In `docs/configuration.md`, under `ui_scale`, say that it scales the layout, spacing and hit targets, and that the zoom keys persist it. Add a CHANGELOG line.
- [ ] **Step 6: Commit** `feat(ui): apply ui_scale through the Gio metric and add persisted zoom keys`.

---

### Task 3: `reduce_motion` steady caret (closes the caret-blink gate)

**Files:**
- Modify: `internal/config/config.go` (`AccessibilityConfig.ReduceMotion bool \`json:"reduce_motion"\``, default `false`), `config_test.go`
- Modify: `internal/ui/theme/resolver.go` (`ResolvedTheme.ReduceMotion`)
- Modify: `internal/ui/panels/editor.go:125` (after `s.editor.Layout`), `internal/ui/components/primitives.go:261-290` (`TextField`), `internal/ui/panels/settings.go` (toggle row)
- Docs: `docs/configuration.md`, `docs/tech-debt.md`, `CHANGELOG.md`

**Interfaces:**
- Produces: `components.SteadyCaretRect(pos f32.Point, textPx, halfWidthPx int) image.Rectangle` = `Min (x−halfWidth, y−textPx)`, `Max (x+halfWidth, y+⌈0.3·textPx⌉)`, with `x`, `y` rounded.
- Produces: `ResolvedTheme.ReduceMotion bool`, copied from `cfg.Accessibility.ReduceMotion`.

- [ ] **Step 1: Write failing tests**
  - `TestSteadyCaretRect`: `pos (10.4, 20)`, `textPx 14`, `halfWidth 1` → `(9,6)-(11,25)`.
  - `TestResolveCarriesReduceMotion`: `ReduceMotion: true` in the config → `true` on the resolved theme.
  - `TestSettingsTogglesReduceMotion`: follow the high-contrast toggle test pattern; clicking the new row flips the config value.
  - `TestConfigJSONRoundTripReduceMotion`: `"reduce_motion": true` survives `Save` then `Load`.
- [ ] **Step 2: Run** the tests. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - **Editor:** when `s.th.ReduceMotion && gtx.Enabled() && gtx.Focused(s.editor)`, push `op.Offset(image.Pt(s.editor.GutterWidth(), 0))` and call `s.editor.TextView().PaintCaret(gtx, colorOp)`. Use the same text color the editor gets from `applyEditorStyle` (Ruling 2). Run this inside the inset closure, right after `s.editor.Layout`.
  - **TextField:** after `material.Editor(...).Layout`, under the same condition (`gtx.Focused(ed) && !ed.ReadOnly`), fill `SteadyCaretRect(ed.CaretCoords(), gtx.Sp(section size), gtx.Dp(1))`, clipped to the field, with the field's text color.
  - **Settings:** add a "Reduce motion" toggle row beside High contrast. It must be keyboard-focusable (a `widget.Clickable` with a focus ring, like its neighbors).
- [ ] **Step 4: Run** `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5: Manual check.** `make run`, then set Reduce motion on in Settings. Type in the editor, then in the Memory address field. For 3 s afterwards, each caret stays visible without flicker. Turn it off: both blink again.
- [ ] **Step 6: Docs.**
  - `docs/configuration.md`: `reduce_motion` gives a steady caret, and there is no animated scrolling to disable on desktop (Ruling 3).
  - `docs/tech-debt.md`: entry "Steady caret is an overlay". Single-line fields draw a slightly taller caret; the upgrade path is a gvcode/Gio blink option or a fork.
  - CHANGELOG line.
- [ ] **Step 7: Commit** `feat(ui): steady caret under accessibility.reduce_motion`.

---

### Task 4: Panel focus, cycling, direct focus, `Esc`, `dim_unfocused`

**Files:**
- Create: `internal/ui/panels/focus.go`, `focus_test.go`
- Modify: `internal/ui/panels/shell.go` (fields, Escape switch at `:498-516`, `dispatch`), `inspector.go` / `memory.go` / `disasm.go` / `console.go` / `explorer.go` layout call sites (wrap in `panelFrame`), `settings.go` (Dim toggle)
- Modify: `internal/config/config.go` (`AccessibilityConfig.DimUnfocused bool \`json:"dim_unfocused"\``), `internal/ui/theme/resolver.go` (`ResolvedTheme.DimUnfocused`)
- Modify: `internal/app/commands.go`, `docs/shortcuts.md`, `docs/configuration.md`, `CHANGELOG.md`

**Interfaces:**
- Produces: `type panelID int` with `panelExplorer, panelEditor, panelRegisters, panelInspector, panelConsole` in cycle order, and `func cyclePanel(cur panelID, dir int) panelID` (wraps).
- Produces: `type panelTag struct{ _ byte }` (non-zero size, so field addresses are distinct Gio tags). Shell fields: `explorerFocus`, `regFocus`, `subFocus`, `consoleFocus panelTag`, and `lastPanel panelID`.
- Produces: `func (s *Shell) panelTag(id panelID) event.Tag` (`s.editor` for `panelEditor`), `func (s *Shell) focusedPanel(gtx layout.Context) panelID`, and `func (s *Shell) focusPanel(gtx layout.Context, id panelID)`.
  - `focusedPanel` maps the region tags, plus these children: `memInput` → Inspector, `consoleInput` → Console, find-bar inputs → Editor, explorer inputs → Explorer. Otherwise it returns `lastPanel`, and it updates `lastPanel`.
- Produces: `Shell.dimTh *uitheme.ResolvedTheme`, a copy of `s.th` with `Palette.HeaderBg = Palette.Bg`. `syncTheme` rebuilds it whenever it re-resolves `s.th`; never allocate it per frame.
- Produces: `func (s *Shell) panelFrame(gtx layout.Context, id panelID, list *widget.List, w layout.Widget) layout.Dimensions`. It:
  1. lays out `w`. When `DimUnfocused` is on and `id != focused`, set `orig := s.th; s.th = s.dimTh` around `w`. Restore only `if s.th == s.dimTh { s.th = orig }`, because a `refreshState` inside `w` may have installed a newer theme;
  2. registers the region tag over the full size;
  3. handles `key.FocusFilter` and `↑ ↓ ⇞ ⇟ ⇱ ⇲` → `list.ScrollBy(±1)`, `ScrollBy(±Position.Count)`, `ScrollTo(0)`, `ScrollTo(math.MaxInt)`;
  4. strokes the `FocusRing` border when the tag is focused, or when `DimUnfocused` is on and `id == lastPanel`.
- Produces: commands
  - `CmdFocusNextPanel "focus.nextPanel" "Focus Next Panel" "Ctrl+F6"`
  - `CmdFocusPrevPanel "focus.prevPanel" "Focus Previous Panel" "Ctrl+Shift+F6"`
  - `CmdFocusRegisters "focus.registers" "Focus Registers" "Ctrl+Alt+G"`
  - `CmdFocusStack "focus.stack" "Focus Stack" "Ctrl+Alt+K"`
  - `CmdFocusMemory "focus.memory" "Focus Memory" "Ctrl+Alt+M"`
  - `CmdFocusDisassembly "focus.disassembly" "Focus Disassembly" "Ctrl+Alt+D"`
  - Stack, Memory and Disassembly set `activeInspectorTab` and then focus `subFocus`. All of them return `false` from `dispatch`, like `console.focus`.

- [ ] **Step 1: Write failing tests** in `focus_test.go`:
  - `TestCyclePanelWraps`: `(panelConsole,+1)→panelExplorer`, `(panelExplorer,-1)→panelConsole`, `(panelEditor,+1)→panelRegisters`.
  - `TestPanelFocusKeys` (router): editor focused → `Ctrl+F6` focuses `&s.regFocus` → `Ctrl+F6` focuses `&s.subFocus` → `Ctrl+Shift+F6` focuses `&s.regFocus`. `Ctrl+Alt+M` focuses `&s.subFocus` with `activeInspectorTab == inspectorTabMemory`. `Ctrl+Alt+D` sets the disassembly tab and `Ctrl+Alt+K` the stack tab. `Ctrl+Alt+G` focuses `&s.regFocus`. `Escape` gives `Focused(s.editor)`.
  - `TestGlobalKeysFromEveryFocusTarget` (router, table over `s.editor`, `&s.explorerFocus`, `&s.regFocus`, `&s.subFocus`, `&s.consoleFocus`, `&s.consoleInput`, `&s.memInput`):
    - focus the target and press `Ctrl+=`; `UIScale` must rise by 0.1;
    - with a stub debug session stopped and `&s.regFocus` focused, `F10` must increment `nexts`.
  - `TestFocusedPanelScrollsWithKeys`: append 300 log lines, focus `&s.consoleFocus`, press `⇟`; `s.consoleList.Position.First > 0`. Then `⇱` → `0`.
  - `TestEscapeOrderKeepsExplorerPrompt`: with an explorer prompt open, `Escape` closes the prompt first; a second `Escape` focuses the editor.
  - `TestDimUnfocusedConfig`: `dim_unfocused` round-trips JSON, the resolver copies it, and the Settings toggle flips it.
  - `TestDimThemeFollowsThemeChange`: with `DimUnfocused` on, change `Theme` through `UpdateConfig` and run one frame. `s.th.ID` is the new theme, and `s.dimTh.Palette.HeaderBg == s.th.Palette.Bg`.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/ui/panels/ -run 'Panel|Focus|Escape|Dim'`. Expected: FAIL.
- [ ] **Step 3: Implement** `focus.go` and wrap the five panels.
  - In the Escape switch, replace the trailing `case s.explorer != nil` with `case s.explorerPromptOpen(): s.explorer.ClosePrompt()`, then `default: gtx.Execute(key.FocusCmd{Tag: s.editor})`.
  - Add the six command rows to `docs/shortcuts.md`.
  - Change the intro sentence "Shortcuts work while the code editor has focus" to "Shortcuts work wherever focus is, except that the `gdb` preset's letters act only in panels".
- [ ] **Step 4: Run** `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5: Manual check.** `make run`. With Dim unfocused on, `Ctrl+F6` walks all five panels: each shows a ring, the other headers recede, and `Esc` returns to the editor.
- [ ] **Step 6: Docs.** In `docs/configuration.md`, describe `dim_unfocused` (what it changes and why text is not dimmed, Ruling 5). Add CHANGELOG lines.
- [ ] **Step 7: Commit** `feat(ui): keyboard panel focus, cycling, direct focus keys and dim_unfocused`.

---

### Task 5: Keymap presets

**Files:**
- Modify: `internal/config/config.go` (`Config.KeymapPreset string \`json:"keymap_preset"\``, constants, `Normalize`), `config_test.go`
- Create: `internal/app/keymaps.go`, `keymaps_test.go`
- Modify: `internal/app/commands.go` (remove `CommandKey`), `commands_test.go`
- Modify: `internal/ui/panels/keymap.go`, `keymap_test.go`, `shell.go` (`NewShell`, `syncTheme`, `handleShortcuts`), `toolbar.go` (labels), `settings.go` (Keymap row)
- Modify: `docs/shortcuts.md` (new format), `docs/configuration.md`, `CHANGELOG.md`

**Interfaces:**
- Produces (config): `KeymapVSCode = "vscode"`, `KeymapJetBrains = "jetbrains"`, `KeymapGDB = "gdb"`, and `func KeymapPresets() []string` (that order). `Normalize` trims and lower-cases the value; unknown or empty → `"vscode"`.
- Produces (app): `type Binding struct { ID CommandID; Key string; PanelOnly bool }`, plus:
  - `func Bindings(preset string) []Binding`: table order; commands with an empty key are omitted; `gdb` letters are appended last; an unknown preset is treated as `vscode`.
  - `func KeyFor(preset string, id CommandID) string`: first non-`PanelOnly` key, or `""`. It replaces `CommandKey`.
- JetBrains overrides (all other commands keep their VS Code key):

  | ID | JetBrains |
  | --- | --- |
  | `run.run` | `Shift+F10` |
  | `debug.continue` | `F9` |
  | `debug.stop` | `Ctrl+F2` |
  | `debug.restart` | `Ctrl+F5` |
  | `debug.toggleBreakpoint` | `Ctrl+F8` |
  | `debug.stepOver` | `F8` |
  | `debug.stepInto` | `F7` |
  | `debug.stepOut` | `Shift+F8` |
  | `debug.runToCursor` | `Alt+F9` |
  | `diag.next` / `diag.prev` | `F2` / `Shift+F2` |
  | `console.focus` | `Alt+F12` |
  | `tab.close` | `Ctrl+F4` |
  | `settings.toggle` | `Ctrl+Alt+S` |
  | `nav.gotoDefinition` | `Ctrl+B` |
  | `nav.findReferences` | `Alt+F7` |
  | `edit.replace` | `Ctrl+R` |

- GDB extras: `{CmdStepInto,"I",true}`, `{CmdStepOver,"O",true}`, `{CmdDebugContinue,"C",true}`, `{CmdStepOut,"F",true}`.
- Produces (panels): `func commandKeymap(preset string, panelTags []event.Tag) (byKey map[shortcut]app.CommandID, filters, promptFilters []event.Filter)`.
  - Global bindings are built as today.
  - Each `PanelOnly` binding yields one `key.Filter{Focus: tag, Name: name}` per tag in `panelTags` (`&s.regFocus`, `&s.subFocus`).
- Produces (panels): `func (s *Shell) keyLabel(label string, id app.CommandID) string`, which reads `s.keymapPreset`. Toolbar calls switch to it.

- [ ] **Step 1: Write failing tests**
  - `TestPresetsHaveNoConflicts` (app): for each of `config.KeymapPresets()`, no two bindings share a `Key`. A bare letter or digit (no modifier) appears only on `PanelOnly` bindings. No binding uses a reserved chord:
    - Gio focus traversal and completion: `Tab`, `Shift+Tab`, `Ctrl+Space`;
    - editing chords that gvcode (`gvcode@v0.8.2/commands.go:92-129`) and Gio `widget.Editor` filter: `Ctrl+A`, `Ctrl+C`, `Ctrl+V`, `Ctrl+X`, `Ctrl+Z`, `Ctrl+Shift+Z`, `Ctrl+Y`;
    - bare navigation keys: `←`, `→`, `↑`, `↓`, `⇱`, `⇲`, `⇞`, `⇟`;
    - Linux VT switching: `Ctrl+Alt+F1`…`Ctrl+Alt+F12`.
  - `TestEveryBindingRoutesFromEveryFocusTarget` (router). Add one test seam to `Shell`: `dispatchHook func(app.CommandID) bool`. When it is set, `handleShortcuts` passes the ID to the hook instead of dispatching, so side effects (Settings opening, the unsaved prompt) cannot block later keys. For each preset, each focus target in {`s.editor`, `&s.memInput`, `&s.consoleInput`, `&s.regFocus`}, and each non-`PanelOnly` binding, focus the target and press the chord; the hook must record that ID. This catches a chord a focused widget swallows.
  - `TestJetBrainsPresetKeys`: spot-check `KeyFor("jetbrains", CmdStepOver) == "F8"`, `CmdStepInto == "F7"`, `CmdToggleBreakpoint == "Ctrl+F8"`, `CmdFileSave == "Ctrl+S"` (inherited).
  - `TestUnknownPresetFallsBackToVSCode`: `Bindings("emacs")` equals `Bindings("vscode")`.
  - `TestNormalizeKeymapPreset` (config): `""` → `vscode`, `" JetBrains "` → `jetbrains`, `"emacs"` → `vscode`.
  - `TestLoadLegacyConfigDefaultsM6Fields`: `Load` a JSON file without the three M6 fields → `KeymapPreset == "vscode"`, `ReduceMotion == false`, `DimUnfocused == false`.
  - `TestEveryPresetKeyParses` (panels): `parseKey` succeeds for every binding of every preset.
  - `TestCommandsUnique` (app): ignore empty keys.
  - `TestShortcutsDocMatchesTable` rewritten. The command table header is `| VS Code (default) | JetBrains | Command | ID |`, and each row is `| <code(KeyFor vscode) or —> | <code(KeyFor jetbrains) or —> | Title | `ID` |`. A `## GDB preset` section has one row `| `I` | Step Into (si) | `debug.stepInto` |` per `PanelOnly` binding. The total row count equals `len(Commands()) + len(gdb PanelOnly bindings)`.
  - `TestPresetSwitchRebindsAtRuntime` (router): with a debug session stopped under `vscode`, `F10` → `nexts==1`. Then `UpdateConfig(KeymapPreset="jetbrains")` and run one frame. `F10` → `nexts` is still 1; `F8` → `nexts==2`. `s.keyLabel("Step Over", app.CmdStepOver) == "Step Over (F8)"`.
  - `TestGDBSingleKeysOnlyInPanels` (router, `gdb` preset, debug session stopped):
    - focus `&s.regFocus`, press `I` → `steps==1`; `O` → `nexts==1`; `F` → `stepOuts` attempted (the disabled reason is logged); `C` → `continues==1`;
    - restart the session; for each of `s.editor`, `&s.memInput`, `&s.consoleInput` and `&s.findBar.findInput` (open the find bar first), focus it and press `I`, `O`, `C`, `F`; the counters must not change.
- [ ] **Step 2: Run** `go test -tags novulkan ./internal/app/ ./internal/config/ ./internal/ui/panels/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `NewShell` and `syncTheme`: when `snap.Config.KeymapPreset != s.keymapPreset`, rebuild `cmdByKey`, `cmdFilters` and `promptFilters`.
  - Settings: a "Keymap" row with prev/next buttons cycling `config.KeymapPresets()`, showing the preset name.
  - Rewrite `docs/shortcuts.md` in the new format.
- [ ] **Step 4: Run** `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5: Docs.** In `docs/configuration.md`, describe `keymap_preset`. Add a CHANGELOG line naming the three presets and the SingleKey letters.
- [ ] **Step 6: Commit** `feat(app,ui): vscode, jetbrains and gdb keymap presets`.

---

### Task 6: Command Palette and palette-only commands

**Files:**
- Create: `internal/app/palette.go`, `palette_test.go`; `internal/ui/panels/palette.go`, `palette_test.go`
- Modify: `internal/app/commands.go`, `keymaps.go` (JetBrains palette key), `internal/ui/panels/shell.go` (`dispatch`, `handleClicks`, Escape switch, modal layering), `explorer.go:433-460` (extract `refresh` into `func (e *ExplorerPanel) Refresh(ctrl *app.Controller, snap app.StateSnapshot)`)
- Modify: `docs/shortcuts.md`, `CHANGELOG.md`

**Interfaces:**
- Produces (app): `func FilterCommands(cmds []Command, query string) []Command`. It splits the query on whitespace; a command matches when every token is a case-insensitive substring of `Title` or `string(ID)`. Order is preserved, and an empty query returns everything.
- Produces (commands; only the first has a default key):

  | Constant | ID | Title | Default key |
  | --- | --- | --- | --- |
  | `CmdPalette` | `palette.open` | Command Palette | `Ctrl+Shift+P` (JetBrains `Ctrl+Shift+A`) |
  | `CmdCycleAssembler` | `toolchain.cycleAssembler` | Switch Assembler (GAS/NASM) | — |
  | `CmdToggleSyntax` | `view.toggleSyntax` | Toggle Intel/AT&T Syntax | — |
  | `CmdCycleRegFormat` | `inspector.cycleFormat` | Cycle Register Format | — |
  | `CmdToggleZebra` | `inspector.toggleZebra` | Toggle Zebra Striping | — |
  | `CmdCopyRegisters` | `inspector.copyRegisters` | Copy Registers as Text | — |
  | `CmdCopyPanel` | `inspector.copyPanel` | Copy Inspector Panel as Text | — |
  | `CmdMemoryGrouping` | `memory.cycleGrouping` | Cycle Memory Grouping (1/2/4/8) | — |
  | `CmdMemoryASCII` | `memory.toggleAscii` | Toggle Memory ASCII Column | — |
  | `CmdConsoleClear` | `console.clear` | Clear Console | — |
  | `CmdConsoleGDBMode` | `console.toggleGdb` | Toggle GDB Console Mode | — |
  | `CmdOpenFolder` | `workspace.openFolder` | Open Folder… | — |
  | `CmdNewFile` | `workspace.newFile` | New File… | — |
  | `CmdRenameFile` | `workspace.rename` | Rename File… | — |
  | `CmdRefreshWorkspace` | `workspace.refresh` | Refresh Workspace | — |
  | `CmdTabNext` | `tab.next` | Next Tab | `Ctrl+Tab` |
  | `CmdTabPrev` | `tab.prev` | Previous Tab | `Ctrl+Shift+Tab` |

  `tab.next`/`tab.prev` wrap around `snap.Tabs` and call `ctrl.SelectTab(id)`. They have the same explorer-prompt exclusion as `tab.close`/`tab.new` in `commandKeymap`.

- Produces (panels): `type CommandPalette struct` with `Open()`, `Close()`, `IsOpen() bool`, and `Layout(gtx layout.Context, th *uitheme.ResolvedTheme, preset string) (app.CommandID, bool)`.
  - `Layout` returns a command when it is chosen with `Enter` or a click.
  - `↑`/`↓` move the selection, clamped. Read `↑`, `↓` and `Enter` with `key.Filter{Focus: &p.input}` *before* laying out the input, as `FindBar` does.
  - Each row shows the title and `app.KeyFor(preset, id)` in `TextMuted`. The selected row has `SelectionBg` plus a `FocusRing` border, a cue that does not rely on color.
  - Opening clears the query, selects row 0 and focuses the input.

- [ ] **Step 1: Write failing tests**
  - `TestFilterCommands` (app): `""` → all; `"step"` → Step Over, Step Into, Step Out in table order; `"DEBUG.STOP"` → Stop; `"zoom out"` → only Zoom Out; `"zzz"` → empty.
  - `TestPaletteListsEveryCommand` (router): `Ctrl+Shift+P` → `s.palette.IsOpen()` and `Focused(&s.palette.input)`, and the row count equals `len(app.Commands())`. This is the "reachable without a pointer" exit check.
  - `TestPaletteRunsCommand` (router): open the palette, `s.palette.input.SetText("zoom in")`, run a frame, press `⏎`. The palette closes, `UIScale` is 1.1 and the editor has focus. Run "focus memory" the same way; `&s.subFocus` is focused. Run "find in file"; the find input is focused. Reopen and press `Escape`: the palette closes and nothing runs.
  - `TestTabNextPrevWrap` (router): with three tabs open, `Ctrl+Tab` from the last tab selects the first, and `Ctrl+Shift+Tab` goes back to the last.
  - `TestPaletteBlocksOtherShortcuts`: with the palette open, `F9` does not toggle a breakpoint.
  - `TestEveryCommandHasHandler` (panels):
    - `dispatch`'s `default` case logs `"[ui] no handler for command " + id` and returns `false`;
    - for each `app.Commands()` entry, on a fresh shell with the stub backend and stub debug engine, call `s.dispatch(gtx, id, snap)` inside a frame;
    - the log line must never appear.
  - `TestToolbarButtonsRouteThroughDispatch`: clicking the assembler button (simulate it via the clickable's `Click`, or press `Space` with the button focused) cycles the assembler exactly once.
- [ ] **Step 2: Run** the tests. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `dispatch` guard: `(s.settings.Open() && id != CmdSettingsToggle) || (s.palette.IsOpen() && id != CmdPalette)` → `false`.
  - Escape switch: the palette case goes right after the unsaved-prompt case.
  - Running a chosen command happens in this order: `s.palette.Close()`, then `gtx.Execute(key.FocusCmd{Tag: s.editor})`, then `s.dispatch(...)`. That way, commands that move focus (`focus.*`, `console.focus`, `edit.find`, `search.workspace`) win.
  - Include `s.palette.IsOpen()` in `wasModalOpen` and `modalOpen` in `Shell.Layout`, as Settings is, so the background is disabled.
  - `handleClicks`: each toolbar, inspector, memory and console button calls `s.dispatch` with its command and drops its duplicated body.
  - Explorer buttons call the same `ExplorerPanel` methods the commands use, including the "Open a folder first…" guards.
  - Lay the palette out in the modal `Expanded` slot, after Settings and the unsaved prompt.
  - Add every new row to `docs/shortcuts.md` (`—` for no key).
- [ ] **Step 4: Run** `go test -race -tags novulkan ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(ui): command palette reaching every command`.

---

### Task 7: Docs, roadmap close and verification

**Files:**
- Modify: `README.md` (accessibility scope paragraph, M6 features, keymap mention), `docs/shortcuts.md` (contextual keys: `Esc` returns to editor from panels; palette keys), `docs/superpowers/specs/2026-12-20-roadmap-milestones.md`, `docs/tech-debt.md`, `CHANGELOG.md`

- [ ] **Step 1: README.** Add an "Accessibility scope" subsection. Supported: low-vision (`ui_scale`, zoom, fonts, high-contrast themes), CVD (`cvd-safe-dark`, non-color cues), visual ergonomics (`reduce_motion`, `dim_unfocused`) and keyboard-only operation (palette, panel focus, presets). Then state the screen-reader limitation in the Global Constraints wording. Link `docs/shortcuts.md` and `docs/configuration.md`; do not copy their tables.
- [ ] **Step 2: Roadmap.**
  - M6 heading gets "**Complete (2026-12-21)**".
  - In the M6 keyboard bullet, replace "`F6`/`Shift+F6` panel cycle" with "`Ctrl+F6`/`Ctrl+Shift+F6` panel cycle (`F6` stays Interrupt)" and add `Ctrl+Alt+K` Stack.
  - Strike through the "Caret-blink switch" gate row and record the closure: overlay caret (Ruling 2), no animated scrolling on desktop (Ruling 3).
- [ ] **Step 3: Tech debt.** Add an entry: "`Ctrl+Shift+=` does not zoom in". Gio reports `+` with Shift; the upgrade path is a second binding per command once `Binding` allows alternates. Confirm that Task 3's caret entry is present.
- [ ] **Step 4: Run** `make ci`. Expected: build, vet, lint and race tests pass with zero `--- SKIP` lines.
- [ ] **Step 5: GUI walkthrough (exit check).** `make run`, using only the keyboard:
  - (a) `Ctrl+Shift+P`, then run "Open Folder…", "Switch Assembler" and "Toggle Zebra Striping";
  - (b) `Ctrl+F6` around all five panels and `Esc` back;
  - (c) `Ctrl+=` ×3, restart the app, and confirm the scale persisted; `Ctrl+0`;
  - (d) switch to `jetbrains` in Settings and debug with `F9`/`F8`/`F7`;
  - (e) switch to `gdb`, `Ctrl+Alt+D`, then `i`/`o`/`c` step the program, while typing `c` in the Memory field types a `c`;
  - (f) select `cvd-safe-dark` with Reduce motion and Dim unfocused on;
  - (g) per-row actions with `Ctrl+F6` / `Tab` / `Space`: open a file from the Explorer tree, switch tabs with `Ctrl+Tab`, toggle a disassembly-row breakpoint, and jump to memory from a register value.
  Record any defect as a fix commit before closing.
- [ ] **Step 6: Commit** `docs: mark Milestone 6 complete and record accessibility scope`.
