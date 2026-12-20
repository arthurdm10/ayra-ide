# Configuration

ASM-IDE stores user preferences in a single JSON file and applies edits live from the Settings modal (`Ctrl+,`) or on startup.

For theme presets, custom JSON theme files, and color token keys, see [theming.md](theming.md).

## File Location & Persistence

* **Path:** `$XDG_CONFIG_HOME/asm-ide/config.json` (fallback: `~/.config/asm-ide/config.json`, resolved via `os.UserConfigDir()`).
* **Atomic saves:** Every save normalizes values, writes deterministic indented JSON to a temporary file in the same directory, syncs it to disk, and replaces `config.json` via `os.Rename`. Parent directories are created automatically.
* **Missing file:** If `config.json` does not exist, ASM-IDE starts with built-in defaults and logs no warning.
* **Corrupted JSON:** If `config.json` cannot be parsed, ASM-IDE logs a warning to the Console panel and falls back to defaults so startup is never blocked.
* **Partial or out-of-range values:** Missing or blank strings fall back to their default value; numeric settings outside their allowed range are clamped, and non-finite floats (`NaN`, `±Inf`) reset to defaults.

## Default `config.json`

This matches `config.DefaultConfig()` verbatim (`theme_overrides` is optional and omitted when empty):

```json
{
  "version": 1,
  "theme": "tokyo-night",
  "accessibility": {
    "ui_scale": 1,
    "focus_ring_width_dp": 2,
    "high_contrast": false
  },
  "fonts": {
    "menu": {
      "family": "Go",
      "size": 12,
      "line_height": 1.3
    },
    "workspace": {
      "family": "Go",
      "size": 12.5,
      "line_height": 1.35
    },
    "editor": {
      "family": "Go Mono",
      "size": 14,
      "line_height": 1.45
    },
    "registers": {
      "family": "Go Mono",
      "size": 12.5,
      "line_height": 1.3
    },
    "stack": {
      "family": "Go Mono",
      "size": 12,
      "line_height": 1.3
    },
    "memory": {
      "family": "Go Mono",
      "size": 12,
      "line_height": 1.3
    },
    "console": {
      "family": "Go Mono",
      "size": 12,
      "line_height": 1.35
    }
  },
  "toolchain": {
    "default_assembler": "gas",
    "run_timeout_sec": 5
  },
  "editor": {
    "tab_width": 4,
    "soft_tabs": true
  }
}
```

Top-level theme keys:

* `version` (`int`, default `1`): Configuration schema version. Values `<= 0` reset to `1`.
* `theme` (`string`, default `"tokyo-night"`): Built-in or custom theme ID. See [theming.md](theming.md).
* `theme_overrides` (`map[string]string`, optional): Partial map of color token keys to hex colors applied on top of `theme`. See [theming.md](theming.md).

## Per-Section Typography (`fonts`)

Each of the 7 IDE regions has independent typography settings under `fonts.<section>`:

| Section Key | Settings Label | Default `family` | Default `size` (sp) | Default `line_height` | Fallback Family |
| --- | --- | --- | --- | --- | --- |
| `menu` | Menu & Toolbar | `Go` | `12.0` | `1.30` | `Go` |
| `workspace` | Workspace Tree | `Go` | `12.5` | `1.35` | `Go` |
| `editor` | Code Editor | `Go Mono` | `14.0` | `1.45` | `Go Mono` |
| `registers` | Registers & Flags | `Go Mono` | `12.5` | `1.30` | `Go Mono` |
| `stack` | Stack Panel | `Go Mono` | `12.0` | `1.30` | `Go Mono` |
| `memory` | Memory / Hex | `Go Mono` | `12.0` | `1.30` | `Go Mono` |
| `console` | Console & Logs | `Go Mono` | `12.0` | `1.35` | `Go Mono` |

### Fields & Clamping Bounds

| Field | Type | Bounds | Behavior |
| --- | --- | --- | --- |
| `family` | `string` | Non-empty | Blank values reset to the section default. |
| `size` | `float32` | `[8.0, 48.0]` sp | Clamped to `[8.0, 48.0]`; non-finite values reset to section default. |
| `line_height` | `float32` | `[1.0, 2.5]` | Multiplier applied to effective font size; clamped to `[1.0, 2.5]`. |

### Effective Font Size Scaling

At render time, `EffectiveFontSize` scales each section's `size` by `accessibility.ui_scale` and clamps the result to `[8.0, 48.0]` sp:

```text
effective_size = clamp(section.size * clamp(ui_scale, 0.75, 2.5), 8.0, 48.0)
line_height_sp = effective_size * section.line_height
```

### System Font Discovery & Fallbacks

* **Bundled fonts:** `Go` (proportional sans) and `Go Mono` (monospace) are embedded in the binary and ready immediately at startup.
* **Linux discovery:** On startup, ASM-IDE runs `fc-list --format=%{family}\t%{file}\n` asynchronously off the UI thread with a 4-second timeout and indexes `.ttf`, `.otf`, and `.ttc` files.
* **Lazy loading & limits:** External font families are parsed from disk only when selected by at least one section. Non-regular files and files larger than `32 MiB` are skipped.
* **Fallback behavior:** If a configured family is unavailable or fails to parse (or before `fc-list` finishes), the section renders with its built-in fallback (`Go` for `menu` and `workspace`; `Go Mono` for `editor`, `registers`, `stack`, `memory`, and `console`) and records a non-fatal warning.

## Accessibility (`accessibility`)

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `ui_scale` | `float32` | `1.0` | `[0.75, 2.5]` | Global multiplier for all section font sizes. Values `<= 0` or non-finite reset to `1.0`. |
| `focus_ring_width_dp` | `float32` | `2.0` | `[1.0, 4.0]` | Focus outline stroke width in `dp` for keyboard-focused controls. |
| `high_contrast` | `bool` | `false` | `true` / `false` | Substitutes `high-contrast-dark` or `high-contrast-light` matching the active theme's polarity unless a `high-contrast-*` theme is already selected. See [theming.md](theming.md). |

### Live Settings Modal

Press `Ctrl+,` (or click **Settings** in the toolbar) to open the live Settings modal. Press `Escape` or click **Close** to dismiss it.

Changes apply on the same frame and save atomically to `config.json`:

* **Theme & High Contrast:** Cycle built-in and custom themes; toggle `high_contrast`.
* **Scale & Focus Ring:** Adjust `ui_scale` in `±0.1` steps and `focus_ring_width_dp` in `±1 dp` steps.
* **Color Overrides:** Cycle through all 29 palette tokens, edit `#RRGGBB` / `#RRGGBBAA` hex values, apply overrides, or reset an individual token.
* **Per-Section Fonts:** Cycle discovered font families and adjust font `size` in `±0.5 sp` steps for each of the 7 sections.
* **Reset Defaults:** Restores the entire configuration to `DefaultConfig()`.

## Toolchain & Editor (`toolchain`, `editor`)

### `toolchain`

| Key | Type | Default | Valid Values / Bounds | Description |
| --- | --- | --- | --- | --- |
| `default_assembler` | `string` | `"gas"` | `"gas"`, `"nasm"` | Initial assembler backend (case-insensitive; unrecognized values reset to `"gas"`). |
| `run_timeout_sec` | `int` | `5` | `[1, 120]` | Maximum execution time in seconds for assembled programs launched via Run. |

### `editor`

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `tab_width` | `int` | `4` | `[1, 16]` | Visual width (and space count when `soft_tabs` is `true`) of an indentation level. |
| `soft_tabs` | `bool` | `true` | `true` / `false` | Inserts spaces on Tab when `true`, or literal `\t` characters when `false`. |
