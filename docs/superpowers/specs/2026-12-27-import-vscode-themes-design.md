# Import VS Code Themes: Design

**Status:** approved 2026-12-27

## Intent

Someone with a favorite VS Code theme can use it in Ayra without rebuilding it by hand. If the theme has hard-to-read colors, Ayra offers to fix them and shows the result before anything is saved.

**Goals**

- Find the user's theme without making them look for its file.
- Preview the original and the improved version side by side.
- Save an ordinary Ayra theme that works without VS Code and can be edited.

**Non-goals:** marketplace downloads, `.vsix` files, TextMate `.tmTheme` files, icon themes, fonts, semantic token colors, `workbench.colorCustomizations`, and following later updates to the original theme.

**Anti-goals:** changing the look of a favorite theme without being asked; failing on the loosely formatted files that real extensions ship.

## Approaches

1. **Find installed themes and save a converted copy (chosen by the user).** Survives uninstalling VS Code and leaves room for a preview. The user must import again to pick up updates.
2. **Read VS Code's themes directly.** Always current, but a theme vanishes with its extension and there is no moment for a preview.
3. **Open a file only.** Least work, but users must dig through a hidden extensions folder.

## What the user sees

Settings > Appearance gets an **Import VS Code Theme…** button under Active Theme. The same command is in the Command Palette. It opens a dialog:

```
Import VS Code Theme
 Theme  [ Kanagawa (VS Code)      ▾ ]  [ Open file… ]

 ┌ Original ───────────┐ ┌ Improved contrast ──┐
 │ _start:             │ │ _start:             │
 │   mov rax, 60  ; hi │ │   mov rax, 60  ; hi │
 │   RAX 0x3c   ZF CF  │ │   RAX 0x3c   ZF CF  │
 └─────────────────────┘ └─────────────────────┘
 3 colors are hard to read: Comment, Line Numbers, …
 [ ] Improve contrast        [ Cancel ] [ Import ]
```

- **Theme list:** themes in use in each editor come first, marked "in use". The first is preselected, in the order VS Code, VS Code OSS, Cursor. The rest are alphabetical. Identical themes found in several editors appear once.
- **Preview:** a fixed assembly sample plus registers, flags, a selected line, the current instruction and a breakpoint, drawn from each palette.
- **Improve contrast:** off by default. When every color passes, the checkbox and second preview are hidden and the dialog says the colors are easy to read.
- **Import:** saves the theme and makes it active. Cancel or Esc changes nothing.
- **Importing again:** if that theme was imported before, the button reads **Replace**, because replacing discards edits to the saved file.
- **Settings that affect the result:** if `high_contrast` or `theme_overrides` is set, a note explains that it still applies on top of the imported theme.
- **Nothing installed:** the dialog says so and offers **Open file…**. With no system file picker, the user can enter a path.

## Finding themes

Read `contributes.themes` from extension `package.json` files in:

- User extensions: `~/.vscode/extensions`, `~/.vscode-oss/extensions`, `~/.cursor/extensions`
- Built-in themes: `resources/app/extensions` under known install folders such as `/usr/share/code`, `/usr/share/cursor` and `/opt/visual-studio-code`

The theme in use comes from `workbench.colorTheme` in each editor's `User/settings.json`. Built-in theme names of the form `%key%` are looked up in `package.nls.json`. An unreadable extension is skipped and does not fail the scan.

The locations are Linux-only for now and sit in a `_linux.go` file; other systems get an empty list and **Open file…**.

## Reading a theme

- Accept comments, trailing commas, a byte order mark, and `#RGB` / `#RGBA` colors.
- Follow `include` (VS Code's built-in themes use it), with a depth limit and cycle check. Included files must stay inside the extension, or inside the chosen file's folder for **Open file…**.
- Accept regular files up to 1 MiB, the existing custom theme limit.
- Skip a color that cannot be parsed. Report an error only when the file is not a theme.
- Decide dark or light from the brightness of the editor background, falling back to the declared type. Tokyo Night Light declares itself dark, so the declared type is not reliable.

## Converting colors

Each Ayra token takes the first VS Code color that is set. Anything still unset inherits from `tokyo-night` or `paper-light`, except that surfaces and text derive from the theme's own editor colors.

| Ayra tokens | VS Code source, in order |
| --- | --- |
| `editor_bg`, `text` | `editor.background`, `editor.foreground` |
| `bg`, `panel_bg`, `header_bg` | activity bar, side bar / panel, title bar / tab strip |
| `border`, `text_muted`, `line_num` | panel or widget border, description text, line number |
| `selection_bg`, `active_line_bg` | editor selection, line highlight |
| `accent`, `focus_ring` | button background or link, focus border |
| `success`, `warning`, `danger` | test or git colors, editor warning, editor error |
| `active_rip_bg`, `breakpoint_dot` | debug stack frame highlight, debug breakpoint icon |
| `reg_changed`, `flag_*` | derived from warning, success and muted text |
| `mnemonic` | assembly mnemonic scope, then `keyword` |
| `register` | assembly register scope, then `variable.language`, `variable` |
| `directive` | assembly directive scope, then `keyword.control.directive`, `storage` |
| `label` | assembly label scope, then `entity.name.function` |
| `number`, `string`, `comment` | `constant.numeric`, `string`, `comment` |

Two rules protect the result:

- **Surfaces must match the editor.** Ayra uses one text color everywhere, while some light VS Code themes have dark side bars. A surface with the opposite brightness to the editor is replaced by a shade of the editor background.
- **Background tints stay translucent** so that text beneath them remains visible.

## Improving contrast

The color pairs and limits in `contrast_test.go` move into production code. The built-in theme tests and the importer then share one list: 4.5:1 for text and 3:1 for markers and focus rings.

For each failing pair, fade a selection or highlight tint first if that is the cause. Then move the foreground lighter or darker by the smallest step that passes on all of its backgrounds, keeping its hue. Near the limits saturation may drop. Colors that already pass do not change. If a pair still cannot pass, the dialog names the color and does not claim it was fixed.

## Structure

- **`internal/config`** (no UI): scanning, reading, converting, contrast fixes and saving. No new dependency.
- **`internal/app`**: runs the scan, load and save in goroutines and publishes immutable results. Results from an earlier selection are dropped.
- **`internal/ui/panels`**: the dialog. The existing native picker gets a configurable title.

The theme is saved atomically to `themes/vscode-<name>.json` in the existing custom theme format. The prefix prevents a clash with built-in IDs such as `tokyo-night`. A failed save shows an error and leaves the active theme alone.

## Testing

- Table tests with small handwritten fixtures, not copies of published themes: comments, byte order mark, short colors, `include` cycles and escapes, wrong declared type, mixed-brightness surfaces, oversized and invalid files.
- Property check: after the fix every pair passes or is reported, and passing colors are unchanged.
- App tests for stale results, failed saves and replacing; UI tests for keyboard use and Cancel.
- A manual run against the themes installed on the development machine, then `make ci`.

## Documentation

Update `docs/theming.md`, `CHANGELOG.md` and, for any known shortcut, `docs/tech-debt.md`.

## Left to the builder

Exact fallback keys, preview sample text, wording, the size of each contrast step, and file names within the packages.
