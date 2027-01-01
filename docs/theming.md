# Theming

Every color in Ayra IDE comes from a palette of 29 named colors, called tokens. They cover the window and its panels, the debugger, the focus ring, and syntax highlighting. You can pick a built-in theme, override individual tokens in `config.json`, or install custom JSON theme files.

For configuration file paths, font settings, and accessibility bounds, see [configuration.md](configuration.md).

## Built-In Themes

| Theme ID | Display Name | Polarity (`dark`) | Notes |
| --- | --- | --- | --- |
| `tokyo-night` | Tokyo Night | `true` | Default theme. |
| `gruvbox-dark` | Gruvbox Dark | `true` | Warm dark palette. |
| `paper-light` | Paper Light | `false` | Light background palette. |
| `cvd-safe-dark` | CVD Safe Dark | `true` | Okabe–Ito hues; verified distinguishable under protanopia, deuteranopia and tritanopia simulation. |
| `high-contrast-dark` | High Contrast Dark | `true` | Pure black background, elevated contrast, high-visibility focus ring. |
| `high-contrast-light` | High Contrast Light | `false` | White surface, pure black text, elevated contrast borders and focus ring. |

### Contrast Requirements

Built-in themes are tested against WCAG 2.2 contrast thresholds: at least **4.5:1** for text, **7:1** on the high-contrast themes, and **3:1** for focus rings, gutter markers, and diagnostic squiggles. Custom themes and `theme_overrides` are not checked automatically. See `contrastRules` in `internal/config/contrast.go` for the full pair list.

### Color-vision-deficiency verification

`cvd-safe-dark` is checked in `internal/config/cvd_test.go` with the Machado et al. 2009 matrices (severity 1.0, linear RGB) for protanopia, deuteranopia and tritanopia. These pairs must keep a CIE76 ΔE of at least 20 under every simulation: Success/Danger, Warning/Danger, Success/Warning, `breakpoint_dot` against `active_rip_bg`, `flag_on_bg` against `panel_bg`, and `reg_changed` against `text`. It is held to the 4.5:1 text threshold, not 7:1.

### Interaction with `accessibility.high_contrast`

When `accessibility.high_contrast` is `true` in `config.json`:

1. If the resolved theme ID already starts with `high-contrast-`, it is used as-is.
2. Otherwise, Ayra IDE substitutes `high-contrast-dark` when the selected theme has `dark: true`, or `high-contrast-light` when `dark: false`.
3. Any `theme_overrides` in `config.json` are still applied after substitution, so explicit per-token overrides remain in effect.

## Partial `theme_overrides` in `config.json`

Use `theme_overrides` to tweak specific tokens without creating a separate theme file:

```json
{
  "theme": "tokyo-night",
  "theme_overrides": {
    "accent": "#2ac3de",
    "active_rip_bg": "#e0af6848",
    "comment": "#737aa2"
  }
}
```

* **Color formats:** `#RRGGBB` (opaque, alpha `ff`) or `#RRGGBBAA` (explicit alpha). The leading `#` is optional when parsed; saved/formatted values use lowercase `#rrggbb` or `#rrggbbaa`.
* **Error handling:** Unknown token keys or invalid hex strings do not prevent startup—Ayra IDE records a warning (shown in the Settings modal) and keeps the base theme's value for that token.
* **Live editing:** Open the **Colors** tab of Settings (`Ctrl+,`, or `Ctrl+Alt+S` in the JetBrains preset), choose any of the 29 palette tokens, enter a hex color, and click **Apply** to write directly to `theme_overrides` (or **Reset** to clear that token's override).

## Importing a VS Code Theme

Open **Settings** > **Appearance** > **Import VS Code Theme…**, or run the same command from the Command Palette. Choose a theme, compare the previews, and press **Import** to save and activate it.

* **Where themes come from:** the extensions of VS Code, VS Code OSS, VSCodium and Cursor in their usual folders, and their built-in themes (Linux; on macOS those of VS Code only). Portable installs, a custom extensions folder and the built-in themes of a Flatpak are not searched. The themes you use there are listed first. **Open file…** reads any other VS Code color theme (`.json`); if it includes other files, they must be in the same folder or below it.
* **Improve contrast:** appears when some colors are hard to read, and is off by default. It makes only those colors lighter or darker, or a highlight more transparent, until they meet the contrast the built-in themes are tested for: 4.5:1 for text, 3:1 for markers and the focus ring. A color that cannot meet it on every background is named in the dialog.
* **What changes:** Ayra IDE has 29 colors, so each takes the closest VS Code color. Most themes have no assembly colors; instructions then use the color of keywords, registers that of variables, directives that of storage types and labels that of functions. A side bar or title bar that is dark in a light theme, or the reverse, gets a shade of the editor background instead, because the same text color is used on all of them.
* **Where it is saved:** `themes/vscode-<name>.json`, an ordinary [custom theme](#custom-json-theme-files) that you can edit and that does not need VS Code. Importing a theme of the same name again replaces that file; the button then reads **Replace**.
* **Not supported:** `.vsix` and `.tmTheme` files, semantic token colors, and `workbench.colorCustomizations` from your VS Code settings.

High Contrast Mode and `theme_overrides` still apply on top of an imported theme.

## Custom JSON Theme Files

Place custom theme files at:

```text
$XDG_CONFIG_HOME/ayra-ide/themes/<id>.json
```

(Fallback: `~/.config/ayra-ide/themes/<id>.json`.)

Set `"theme": "<id>"` in `config.json`, or select it directly in the Settings modal. Custom themes appear in the theme list by `name`, ordered by ID after the 6 built-in presets. Themes that share a name are shown with their IDs.

### Schema

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | `string` | No | Human-readable display name. Defaults to `<id>` if omitted or blank. |
| `dark` | `bool` | No | Polarity (`true` for dark, `false` for light). Defaults to `false` if omitted, so set it for a dark theme. Controls default inheritance and `high_contrast` substitution. |
| `base` | `string` | No | Built-in theme ID to inherit unset tokens from. When omitted or unrecognized, inherits from `tokyo-night` (`dark: true`) or `paper-light` (`dark: false`). |
| `colors` | `map[string]string` | No | Token overrides in `#RRGGBB` or `#RRGGBBAA` format. Unspecified tokens inherit from `base`. |

### Validation & Safety Rules

* **Theme IDs:** `<id>` must match `[A-Za-z0-9_-]+`. Empty IDs, dots, slashes, and path traversal sequences are rejected.
* **Built-in precedence:** A custom file cannot override a built-in theme ID (built-in IDs are resolved first and skipped during custom theme discovery).
* **File restrictions:** Theme files are opened confined to the themes directory and must be regular files no larger than `1 MiB` (`1,048,576` bytes). Directories, FIFOs, and symlinks escaping the themes directory are rejected (and theme discovery ignores symlinks and non-regular entries).
* **Fallback:** Missing, unreadable, oversized, or invalid custom themes fall back to `tokyo-night` with a warning.

### Example Custom Theme

Save as `~/.config/ayra-ide/themes/nord-asm.json`:

```json
{
  "name": "Nord ASM",
  "dark": true,
  "base": "tokyo-night",
  "colors": {
    "bg": "#242933",
    "panel_bg": "#2e3440",
    "header_bg": "#3b4252",
    "editor_bg": "#2e3440",
    "selection_bg": "#4c566ac0",
    "active_line_bg": "#3b425290",
    "border": "#434c5e",
    "text": "#eceff4",
    "text_muted": "#81a1c1",
    "accent": "#88c0d0",
    "focus_ring": "#88c0d0",
    "mnemonic": "#81a1c1",
    "register": "#bf616a",
    "directive": "#b48ead",
    "label": "#ebcb8b",
    "number": "#d08770",
    "string": "#a3be8c",
    "comment": "#616e88"
  }
}
```

## Color Token Reference (29 Keys)

All keys returned by `config.PaletteKeys()` are listed below. Tokens marked *(supports alpha)* commonly use `#RRGGBBAA` translucency.

### Window and panels

| Token Key | Name in Settings | Purpose |
| --- | --- | --- |
| `bg` | Background | Root window background and outer gutters. |
| `panel_bg` | Panel Background | Background for side panels, console, and modal surfaces. |
| `header_bg` | Header Background | Toolbar, panel header strips, and status bar background. |
| `editor_bg` | Editor Background | Assembly code editor canvas background. |
| `selection_bg` | Selection | Selected text highlight in the editor *(supports alpha)*. |
| `active_line_bg` | Active Line | Current caret line highlight in the editor *(supports alpha)*. |
| `border` | Border | Panel dividers, input borders, and control outlines. |

### Text

| Token Key | Name in Settings | Purpose |
| --- | --- | --- |
| `text` | Text | Primary foreground text across editor and panels. |
| `text_muted` | Muted Text | Secondary labels, inactive metadata, and other low-emphasis text. |
| `line_num` | Line Numbers | Editor gutter line numbers. |

### Semantic & Accessibility

| Token Key | Name in Settings | Purpose |
| --- | --- | --- |
| `accent` | Accent | Primary interactive highlight and active control emphasis. |
| `success` | Success | Passing build/run status and positive indicators. |
| `warning` | Warning | Non-fatal warnings and caution indicators, the current-instruction arrow, and system, privileged, I/O and trap instructions in the editor. |
| `danger` | Danger | Build/runtime errors and destructive actions. |
| `reg_changed` | Changed Register | Highlight color for CPU registers whose value changed on the last step. |
| `flag_on_bg` | Set Flag Background | Background of set (`1`) `RFLAGS` pills *(supports alpha)*. |
| `flag_on_fg` | Set Flag Text | Foreground text of set (`1`) `RFLAGS` pills. |
| `flag_off_bg` | Clear Flag Outline | Outline of cleared (`0`) `RFLAGS` pills, which have no fill. |
| `flag_off_fg` | Clear Flag Text | Foreground text of cleared (`0`) `RFLAGS` pills. |
| `active_rip_bg` | Current Instruction | Highlight behind the currently executing `RIP` line *(supports alpha)*. |
| `breakpoint_dot` | Breakpoint Dot | Breakpoint marker rendered in the editor gutter. Disabled breakpoints use `text_muted`. |
| `focus_ring` | Focus Ring | Keyboard focus indicator drawn at `accessibility.focus_ring_width_dp`. |

### Syntax (`x86-64`)

These colors apply to the editor and to the instructions in the **Disassembly** tab. Bold, italic and underline are for the editor only.

| Token Key | Name in Settings | Purpose |
| --- | --- | --- |
| `mnemonic` | Mnemonic | x86-64 instructions (e.g. `mov`, `lea`, `add`), rendered bold. System, privileged, I/O and trap instructions (e.g. `syscall`, `cpuid`, `hlt`) use `warning` instead, bold and underlined. |
| `register` | Register | CPU registers (e.g. `rax`, `rsp`, `xmm0`, `%rdi`). |
| `directive` | Directive | Assembler directives (e.g. `.text`, `.global`, `section`, `db`). |
| `label` | Label | Symbol and jump labels (e.g. `_start:`, `.loop:`), rendered bold. |
| `number` | Number | Decimal, hex (`0x...`), and immediate numeric literals. |
| `string` | String | Quoted string and character literals. |
| `comment` | Comment | Comments of the selected assembler (`;` with NASM; `#`, `//` and `/* */` with GAS and Clang), rendered italic. |
