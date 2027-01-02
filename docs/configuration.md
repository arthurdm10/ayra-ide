# Configuration

Ayra IDE stores user preferences in a single JSON file and applies edits live from the Settings modal (`Ctrl+,`) or on startup.

For theme presets, custom JSON theme files, and color token keys, see [theming.md](theming.md).

## File Location & Persistence

* **Path:** `$XDG_CONFIG_HOME/ayra-ide/config.json` (fallback: `~/.config/ayra-ide/config.json`, resolved via `os.UserConfigDir()`).
* **Atomic saves:** Every save normalizes values, writes deterministic indented JSON to a temporary file in the same directory, syncs it to disk, and replaces `config.json` via `os.Rename`. Parent directories are created automatically.
* **Editing by hand:** Close Ayra IDE first. It reads `config.json` only at startup, and its next save (a Settings change or a zoom step) overwrites what you edited meanwhile. Keys Ayra IDE does not know are dropped on save.
* **Missing file:** If `config.json` does not exist, Ayra IDE starts with built-in defaults and logs no warning.
* **Corrupted JSON:** If `config.json` cannot be parsed, Ayra IDE renames the whole file to `config.json.corrupt-<YYYYMMDD-HHMMSS>`, logs a warning to the Console panel, and falls back to defaults so startup is never blocked and the next save cannot overwrite the broken file. Besides broken syntax, this covers comments, duplicate keys, numbers too large for their type, and values of the wrong type, such as `"8"` or `4.0` for `tab_width`.
* **Outside file changes:** Open workspace files are polled every 2 seconds. A clean tab reloads silently when changed on disk; a tab with unsaved edits keeps your text, shows a warning in the editor bar, and prompts to **Overwrite**, **Reload**, or **Cancel** on Save (and a deleted file keeps its text until Save recreates it).
* **Partial or out-of-range values:** Missing or blank strings fall back to their default value; numeric settings outside their allowed range are clamped.

## Default `config.json`

This matches `config.DefaultConfig()` verbatim (`theme_overrides` and `keybindings` are optional and omitted when empty):

```json
{
  "version": 1,
  "theme": "tokyo-night",
  "keymap_preset": "vscode",
  "accessibility": {
    "ui_scale": 1,
    "focus_ring_width_dp": 2,
    "high_contrast": false,
    "reduce_motion": false,
    "dim_unfocused": false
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
    },
    "explain": {
      "family": "Go Mono",
      "size": 13,
      "line_height": 1.45
    }
  },
  "toolchain": {
    "default_assembler": "gas",
    "run_timeout_sec": 5
  },
  "editor": {
    "tab_width": 4,
    "soft_tabs": true,
    "show_machine_code": false
  },
  "debug": {
    "abi_check": true,
    "annotations": true
  },
  "ai": {
    "enabled": false,
    "provider": "http",
    "base_url": "http://localhost:11434/v1",
    "model": "",
    "timeout_sec": 120
  }
}
```

Top-level theme keys:

* `version` (`int`, default `1`): Configuration schema version. Values `<= 0` reset to `1`.
* `theme` (`string`, default `"tokyo-night"`): Built-in or custom theme ID. See [theming.md](theming.md).
* `theme_overrides` (`map[string]string`, optional): Partial map of color token keys to hex colors applied on top of `theme`. See [theming.md](theming.md).

## Per-Section Typography (`fonts`)

Each of the 8 IDE regions has independent typography settings under `fonts.<section>`:

| Section Key | Settings Label | Default `family` | Default `size` (sp) | Default `line_height` | Fallback Family |
| --- | --- | --- | --- | --- | --- |
| `menu` | Menu & Toolbar | `Go` | `12.0` | `1.30` | `Go` |
| `workspace` | Workspace Tree | `Go` | `12.5` | `1.35` | `Go` |
| `editor` | Code Editor | `Go Mono` | `14.0` | `1.45` | `Go Mono` |
| `registers` | Registers & Flags | `Go Mono` | `12.5` | `1.30` | `Go Mono` |
| `stack` | Stack Panel | `Go Mono` | `12.0` | `1.30` | `Go Mono` |
| `memory` | Memory / Hex | `Go Mono` | `12.0` | `1.30` | `Go Mono` |
| `console` | Console & Logs | `Go Mono` | `12.0` | `1.35` | `Go Mono` |
| `explain` | AI Explain | `Go Mono` | `13.0` | `1.45` | `Go Mono` |

### Fields & Clamping Bounds

| Field | Type | Bounds | Behavior |
| --- | --- | --- | --- |
| `family` | `string` | Non-empty | Blank values reset to the section default. |
| `size` | `float32` | `[8.0, 48.0]` sp | Clamped to `[8.0, 48.0]`. |
| `line_height` | `float32` | `[1.0, 2.5]` | Multiplier applied to effective font size; clamped to `[1.0, 2.5]`. |

### Effective Font Size

`EffectiveFontSize` clamps each section's `size` to `[8.0, 48.0]` sp. It does not apply `accessibility.ui_scale`: the UI scales the whole layout once, through the Gio metric (see below), so scaling the size here too would scale text twice.

```text
effective_size = clamp(section.size, 8.0, 48.0)
line_height_sp = effective_size * section.line_height
```

### System Font Discovery & Fallbacks

* **Bundled fonts:** `Go` (proportional sans) and `Go Mono` (monospace) are embedded in the binary and ready immediately at startup.
* **Linux discovery:** On startup, Ayra IDE runs `fc-list --format=%{family}\t%{file}\n` asynchronously off the UI thread with a 4-second timeout and indexes `.ttf`, `.otf`, and `.ttc` files.
* **Lazy loading & limits:** External font families are parsed from disk only when selected by at least one section. Non-regular files and files larger than `32 MiB` are skipped.
* **Fallback behavior:** If a configured family is unavailable or fails to parse (or before `fc-list` finishes), the section renders with its built-in fallback (`Go` for `menu` and `workspace`; `Go Mono` for `editor`, `registers`, `stack`, `memory`, `console`, and `explain`) and records a non-fatal warning.

## Keymap (`keymap_preset`)

`keymap_preset` selects the shortcut table. Values are case-insensitive; an empty or unknown value falls back to `vscode`. Change it in Settings (**Keybindings** tab, `Keymap Preset`), which lists the presets as VS Code, JetBrains and GDB; the new keys apply on the next frame.

| Value | Keys |
| --- | --- |
| `vscode` (default) | The table in [shortcuts.md](shortcuts.md). |
| `jetbrains` | Debug keys follow IntelliJ (`F8` step over, `F7` step into, `F9` resume, `Ctrl+F8` breakpoint, `Shift+F10` run). Every command not listed under JetBrains in shortcuts.md keeps its VS Code key. |
| `gdb` | VS Code keys plus the letters `I` (step into), `O` (step over), `C` (continue) and `F` (step out), active only while the Registers, the Stack/Memory panel or the Disassembly tab has focus. |

### Custom keys (`keybindings`)

`keybindings` maps command IDs, listed in [shortcuts.md](shortcuts.md), to keys that replace those of the preset. It is easiest to edit in Settings ([Changing a shortcut](shortcuts.md#changing-a-shortcut)).

```json
{
  "keymap_preset": "vscode",
  "keybindings": {
    "debug.stepOver": "Ctrl+J",
    "run.run": ""
  }
}
```

* An empty string leaves the command without a key.
* A custom key wins over the preset: if it belongs to another command there, that command has no key.
* Custom keys stay in place when the preset changes.
* A key is `Ctrl`, `Shift` and `Alt` in any combination, then one character, `F1`–`F12`, `Enter`, `Tab`, `Space`, `Left`, `Right`, `Up`, `Down`, `Home`, `End`, `PageUp`, `PageDown`, `Backspace` or `Delete`.
* An invalid or refused key is ignored and the command keeps its preset key. If two commands have the same custom key, the first in the table of shortcuts.md gets it. These cases and unknown command IDs are listed at the end of the **Keybindings** tab.

## Accessibility (`accessibility`)

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `ui_scale` | `float32` | `1.0` | `[0.75, 2.5]` | Scales the whole layout: text, spacing, gutters, hit targets and dialogs. `Ctrl+=` / `Ctrl+-` step it by `0.1` and `Ctrl+0` resets it; each change is saved to `config.json`. Values `<= 0` reset to `1.0`. |
| `focus_ring_width_dp` | `float32` | `2.0` | `[1.0, 4.0]` | Focus outline stroke width in `dp` for keyboard-focused controls. |
| `reduce_motion` | `bool` | `false` | `true` / `false` | Keeps text carets steady instead of blinking (code editor and single-line fields). Desktop scrolling never animates (touch fling only), so there is no scroll animation to disable. |
| `dim_unfocused` | `bool` | `false` | `true` / `false` | Recedes the header strips of panels without focus into the window background and keeps a focus ring on the panel that has it. Content text is not dimmed, so it keeps its contrast. |
| `high_contrast` | `bool` | `false` | `true` / `false` | Substitutes `high-contrast-dark` or `high-contrast-light` matching the active theme's polarity unless a `high-contrast-*` theme is already selected. See [theming.md](theming.md). |

### Live Settings Modal

Press `Ctrl+,` (or click **Settings** in the toolbar) to open the live Settings modal. Press `Escape` or click **Close** to dismiss it.

The tabs on the left are **Appearance** (theme, accessibility and scale), **Colors**, **Fonts** and **Keybindings**. Changes apply on the same frame and save atomically to `config.json`:

* **Theme & High Contrast:** Choose a built-in or custom theme by name (`config.json` stores its ID); toggle `high_contrast`.
* **VS Code Themes:** **Import VS Code Theme…** saves a VS Code theme as a custom theme. See [theming.md](theming.md#importing-a-vs-code-theme).
* **Reduce Motion & Dim Unfocused:** Toggle `reduce_motion` and `dim_unfocused`.
* **Scale & Focus Ring:** Adjust `ui_scale` in `±0.1` steps and `focus_ring_width_dp` in `±1 dp` steps.
* **Color Overrides:** Choose any of the 29 palette tokens by name ([theming.md](theming.md) maps names to token keys), edit `#RRGGBB` / `#RRGGBBAA` hex values, apply overrides, or reset an individual token.
* **Per-Section Fonts:** Choose a discovered font family and adjust font `size` in `±0.5 sp` steps for each of the 8 sections.
* **Keybindings:** Choose the keymap preset, search the commands and change their shortcuts.
* **Reset Defaults:** Restores the entire configuration, custom shortcuts included, to `DefaultConfig()`.

Themes, keymap presets, palette tokens and fonts open as dropdown lists; [Keyboard Shortcuts](shortcuts.md) has their keys. The theme list is read when it opens, so a theme file added while Ayra IDE runs appears the next time.

## Toolchain, Editor & Debugger (`toolchain`, `editor`, `debug`)

### `toolchain`

| Key | Type | Default | Valid Values / Bounds | Description |
| --- | --- | --- | --- | --- |
| `default_assembler` | `string` | `"gas"` | `"gas"`, `"nasm"`, `"clang"` | Initial assembler backend (case-insensitive; unrecognized values reset to `"gas"`). If it is not installed, the first installed one of GAS, NASM and Clang is used. |
| `run_timeout_sec` | `int` | `5` | `[0, 120]` | Processor time in seconds that a program started with Run may use. It ends an endless loop; time a program spends waiting, for input or in a sleep, does not count. `0` means no limit. Stop ends a program at any time, and Interrupt sends `Ctrl+C`. A Record and Replay recording and each testcase are limited by elapsed time instead, typing included. |

Run and Debug give the program a real terminal. Its output appears in the Console, and the **Program Input** row under the Console, labelled `stdin`, sends typed lines to it: `Enter` sends a line, `Ctrl+D` sends end-of-file, and `Escape` returns to the editor. A program can wait for input as long as it likes; Stop ends it.

### `editor`

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `tab_width` | `int` | `4` | `[1, 16]` | Visual width (and space count when `soft_tabs` is `true`) of an indentation level. |
| `soft_tabs` | `bool` | `true` | `true` / `false` | Inserts spaces on Tab when `true`, or literal `\t` characters when `false`. |
| `show_machine_code` | `bool` | `false` | `true` / `false` | Shows the bytes the assembler emitted for each line beside the editor text after a build, in the built file and the files it includes. The bytes are those of the last successful build: after an edit, each line whose text is unchanged keeps them at its new position, and a changed or added line shows none until the next build (undo restores them). Unchanged lines are not reassembled, so after changing a macro, an `.equ`/`%define` or the distance of a jump, or putting lines inside a comment or disabled block, build again to see what they assemble to now. A `~` before the bytes marks them as old: the shown text or the built file differs from what was built, another file of the build was changed and saved, deleted or renamed, or the assembler, its flags or the include paths are no longer those of the build. Link options do not count. A change made by another program to a file that is not open is seen only after the Explorer rescans the folder, and only for `.s`, `.asm`, `.inc`, `.mac`, `.nasm`, `.gas` and `.def` files. When several places changed, some unchanged lines between them can show none; of two identical lines, the bytes can appear beside the other one. A file included more than once shows the bytes of the first time. Files included from a macro or by an absolute path show none, and neither do included files with NASM 2.15. At most 8 bytes of a line are shown, fewer in a narrow editor so that the column takes no more than a third of it, and the column is left out when not even 3 bytes fit (for example at 200% in a 1280×800 window). `Toggle Machine-Code Bytes` (`view.toggleMachineCode`) flips and saves it. |

The Tab key goes on with the indent a file already has. In a file indented with spaces it inserts as many spaces as the file's most common indent, and in a file indented with tabs it inserts a tab, whatever `soft_tabs` says. A file without indented lines follows both settings, and a tab character is `tab_width` columns wide, except in a file indented with spaces, where it is as wide as the file's indent.

`Format Document` (`edit.formatDocument`) uses `tab_width` and `soft_tabs` for its indent, and is one undo step. It only changes whitespace between tokens, never a token's text, and running it twice changes nothing more:

1. Labels start at column 0 and keep their colon as written. Trailing whitespace is removed, blank lines are kept, and the file ends with one newline.
2. A statement that started at column 0 (`section`, `global`, `%include`, macro lines) stays there; any other statement gets one indent.
3. A statement after a label starts at the indent column, or one space after a label that is as long as the indent.
4. The mnemonic or directive is padded to 8 columns, with at least one space before the operands.
5. A comma outside quotes has no space before it and one after it.
6. With GAS and Clang, `;` separates statements: the first is formatted as above, and each later one follows its `;` after one space, with one space before its operands.
7. A trailing comment starts at column 40, or one space after code that is longer; a comment-only line keeps column 0 or gets one indent.
8. A line with a `/* */` comment on it is formatted too: the code around the comment follows the rules above, and the space around a comment inside a statement is kept. A comment that goes on in the next line is not moved to column 40.
9. A statement that goes on in the next line, after such a comment or a NASM `\`, is formatted line by line. The later lines keep their leading space and get only the comma and trailing-comment rules; the `\` and the space before it stay.
10. Text inside quotes and comments is never touched. These lines are kept as written: a line that starts in a string or a `;`, `#` or `//` comment, a line that ends in an open GAS string, the lines of a comment block that have no code, and a NASM line that ends in `\` and spaces, which would continue if they were trimmed. A source that ends in a comment block or an open string keeps its end, as does one with a GAS string over several lines and no newline at its end.

The selected assembler decides where quotes end, whatever the file extension: with NASM only backtick strings take `\` escapes, so `"C:\"` ends at its last quote; with GAS and Clang `\"` is an escaped quote. It also decides what a comment is: `;` with NASM; `#`, `//` and `/* */` with GAS and Clang.

### `debug`

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `abi_check` | `bool` | `true` | `true` / `false` | Reports System V ABI violations (changed callee-saved registers, a misaligned stack at a `call`) in the Console and the ABI warning banner while stepping. `Toggle ABI Checker (System V)` (`debug.toggleAbiCheck`) flips and saves it. |
| `annotations` | `bool` | `true` | `true` / `false` | Applies WATCH, ASSERT and LOG comments of the built file and the files it includes to debug sessions. See [Debugging](debugging.md#source-annotations). |

### `ai`

Opt-in "Explain with AI", off by default. See [AI Explain](ai-explain.md).

| Key | Type | Default | Bounds | Description |
| --- | --- | --- | --- | --- |
| `enabled` | `bool` | `false` | `true` / `false` | Turns AI Explain on. |
| `provider` | `string` | `"http"` | `"http"`, `"claude"`, `"codex"` | `"http"` calls an OpenAI-compatible endpoint; `"claude"` and `"codex"` run that CLI. Unknown values become `"http"`. |
| `base_url` | `string` | `"http://localhost:11434/v1"` | `http` or `https` URL with a host, no `user:password@`, query or fragment | Endpoint for `"http"`. A trailing `/` is removed; an invalid value becomes the default. |
| `model` | `string` | `""` | | Model for `"http"`; the CLIs use their own default. |
| `timeout_sec` | `int` | `120` | `5` to `600` | Time limit for one request, in seconds. |

The API key is read from the `AYRA_AI_API_KEY` environment variable and is never stored in `config.json`.

## Project Configuration (`.ayra.json`)

An optional `.ayra.json` file in the root directory of an opened workspace folder overrides assembler selection, entry file, include paths, runtime arguments, and linker settings for that project.

* **Optional by default:** If `.ayra.json` is absent, Ayra IDE uses built-in defaults and logs no warning.
* **Safe loading:** Opened through an `os.Root` handle with a regular-file check and a `1 MiB` size cap. Malformed JSON or a value of the wrong type logs a warning to the Console panel, and the folder opens with defaults. An unknown key logs a warning that names it, and the other keys still apply. A `.ayra.json` that is too large, is not a regular file or links outside the folder keeps the folder from opening; the Console says why.
* **Applying changes:** Saving `.ayra.json` does not apply it. Run **Refresh Workspace** (Command Palette or Explorer) to reload it. A changed `assembler` applies only when the folder is opened again.

### Example `.ayra.json`

This matches `workspace.ProjectConfig` verbatim (all fields are optional):

```json
{
  "assembler": "nasm",
  "entry_file": "src/main.asm",
  "include_paths": [".", "include"],
  "args": ["--verbose", "input.txt"],
  "extra_asm_flags": ["-w+all"],
  "extra_link_flags": ["-z", "noexecstack"],
  "link_libc": false,
  "machine": "",
  "tests_dir": "tests"
}
```

> **Only build projects you trust.** `extra_asm_flags` and `extra_link_flags` go to the assembler and linker as written, and some of their options run other programs (`gcc -wrapper`, for example). Run, Debug, Run Testcases, **Show Size Report**, `--headless` and `--grade --dump` all use them, so a project can run commands on your machine even through the size report, which does not start the program itself. Read the `.ayra.json` of a project from someone else before you build it.

### Fields

| Key | Type | Default | Description |
| --- | --- | --- | --- |
| `assembler` | `string` | `""` (inherit) | `"gas"`, `"nasm"` or `"clang"` (case-insensitive). Auto-selects the matching backend if available on `PATH`; unsupported values are ignored with a warning. |
| `entry_file` | `string` | `""` | Workspace-relative path to the main source file. Opened on folder load (when no specific file is targeted) and built automatically when an `.inc` header tab is active (using its open buffer if dirty). |
| `include_paths` | `[]string` | `[]` | Workspace-relative directories passed via `-I` to `as`, `nasm` or `clang` (after the active source file's directory and the workspace root; the directory Ayra was started in is searched last). `"."` is allowed; entries are deduplicated in order, and NASM paths are normalized with a trailing path separator. |
| `args` | `[]string` | `[]` | Runtime CLI arguments forwarded to `Run`, `Run Testcases` and the debugger (preserved verbatim, including empty strings). |
| `extra_asm_flags` | `[]string` | `[]` | Extra flags appended directly to the assembler command (blank elements are dropped). Relative `-I` directories are taken from the workspace root. The assembler runs in a temporary directory, so write any other path in full. |
| `extra_link_flags` | `[]string` | `[]` | Extra flags appended directly to the linker command (blank elements are dropped). |
| `link_libc` | `bool` | `false` | When `true`, links with `gcc -no-pie -g` for libc `main` programs instead of `ld` (requires `gcc` on `PATH`). |
| `machine` | `string` | `""` | `"boot-sector"` or `"kernel"` builds a program without an operating system, and Run and Debug boot it in QEMU. See [Boot sectors and kernels](bare-metal.md). |
| `tests_dir` | `string` | `""` | Workspace-relative directory of testcase fixtures for `Run Testcases`; `tests` when empty, `"."` for the workspace root. |
| `disable_ai` | `bool` | `false` | `true` turns AI Explain off for this project. A project file cannot turn it on. A `.ayra.json` that cannot be read or parsed also turns it off, and so does a key that differs only in case, `_` or `-` (such as `disableAI`), unless its value is `false`. See [AI Explain](ai-explain.md). |

### Testcase Layout

Each `NAME.out` file in the tests directory is one testcase: the expected stdout, compared byte for byte. `NAME.in` (optional) is fed to stdin and `NAME.exit` (optional, `0`–`255`, default `0`) is the expected exit code. Every case runs for at most `toolchain.run_timeout_sec` seconds, or 10 s when that is `0`. Output over 1 MiB fails the case. The files must be regular files of at most 64 MiB together, and a symlink among them may not leave the workspace folder. `Stop` ends a running batch.

### Path Containment

`entry_file`, `tests_dir` and every entry in `include_paths` must remain inside the workspace root. Absolute or rooted paths, `..` traversal, NUL bytes, and symlinks resolving outside the workspace root are rejected with a warning and ignored.

### IDE-Owned Build Defaults & Starter Templates

* **GAS (`gas`):** `as --64 -g`, plus flags that write the listing `show_machine_code` reads
* **Clang (`clang`):** `clang -c -x assembler --target=x86_64-linux-gnu -g`, linked with `ld` or `gcc` like GAS. It reads GAS syntax and is used only when you choose it; no file extension selects it.
  * `extra_asm_flags` must be flags Clang accepts. GAS-only ones such as `--noexecstack` fail the build with Clang's own error.
  * Clang builds show no machine-code bytes beside the source, because Clang writes no listing.
  * In Intel syntax, Clang reads a constant computed from positions, such as `len = . - msg`, as a memory address: `mov rdx, len` loads from address `len`, where GAS loads the number, and the program usually crashes. Write `mov rdx, OFFSET len`, which means the number in both. Inside an address Clang drops the minus sign or scale of such a constant, so `[rbp - len]` becomes `[rbp + len]`: define `neg_len = -len` first and write `[rbp + neg_len]`. A Clang build shows a warning on each such line it finds. A constant passed to a macro is marked where you use the macro: load it into a register first (`mov rax, OFFSET len`) and pass the register.
* **NASM (`nasm`):** `nasm -Xgnu -f elf64 -g -F dwarf`, plus `-l` for the same listing
  * Breakpoints inside `%include` files need NASM 2.16 or newer. With NASM 2.15 (for example Ubuntu 22.04's package) the debugger cannot find included files. Breakpoints in the main `.asm` file work, because the IDE corrects the debug information that 2.15 writes: it records the program as 0 bytes long, and GDB would ignore its line numbers.
* **Linking:** `ld` (static non-PIE ELF64) when `link_libc` is `false`, or `gcc -no-pie -g` when `link_libc` is `true`.
* **Build warnings:** Every build also checks the file it builds for common mistakes and marks the lines. The program is built all the same. Macros, repeat blocks and conditional blocks are not checked. Besides labels that nothing refers to, it finds:
  * Code that runs past the last instruction of `.text`, because an exit system call or `ret` is missing.
  * A read of `rcx` or `r11` after `syscall`, which overwrites both.
  * `int 0x80` in 64-bit code. It uses the 32-bit interface, where the call numbers differ (`1` is `exit`, not `write`) and pointers are cut to 32 bits, so a buffer on the stack is not found. Use `syscall`. Code after `bits 32` or `.code32` gets no warning, but code that is 32-bit only because of `extra_asm_flags` does.
  * A `mov`, `movzx` or `movsx` that reads more bytes than the single value at a label, such as `mov rax, [b]` with `b db 1`: the other seven bytes come from whatever follows `b`. Read it with `movzx eax, byte [b]`. There is no warning when more data, padding, a macro or an include follows the value, or for a label plus an offset or index.
* **Starter templates:** 6 built-in Linux x86-64 templates are available from the Explorer sidebar's **New File** button (the page with a plus) or **New File…** in the Command Palette. Click **Template:** in the dialog to step from **Empty** through them:
  * `gas-start` (**GAS `_start`**) — standalone `as` + `ld` with direct syscalls (`_start`, `link_libc: false`, default file `main.s`).
  * `gas-main` (**GAS `main` (libc)**) — `as` + `gcc -no-pie -g` calling `puts` (`main`, `link_libc: true`, default file `main.s`).
  * `nasm-start` (**NASM `_start`**) — standalone `nasm` + `ld` with direct syscalls (`_start`, `link_libc: false`, default file `main.asm`).
  * `nasm-main` (**NASM `main` (libc)**) — `nasm` + `gcc -no-pie -g` calling `puts` (`main`, `link_libc: true`, default file `main.asm`).
  * `gas-scratch` (**GAS scratchpad**) and `nasm-scratch` (**NASM scratchpad**) — a marked area for instructions above an `exit(0)` stub (default files `scratch.s` and `scratch.asm`). **New Scratchpad** opens the same text in a scratch tab; see [Tutorials](tutorials.md#run-through-this-line-and-the-scratchpad).
  * *Note:* When creating a libc (`main`) file inside a workspace folder, set `"link_libc": true` in `.ayra.json` so workspace builds link with `gcc -no-pie -g`.

### Bundled I/O Includes (`io64.inc` / `io64.s`)

Ayra IDE bundles freely reusable ([0BSD](../LICENSE-EXAMPLES)), zero-libc Linux x86-64 I/O macro libraries and exposes them automatically through an `-I` directory. It is searched after the source file's directory, the workspace root and `include_paths`, so a file with the same name there takes precedence, but before any `-I` in `extra_asm_flags`:

* **NASM:** `%include "io64.inc"`
* **GAS:** `.include "io64.s"` (expects `.intel_syntax noprefix`)

Both files define the same 5 macros (guarded to emit helpers once per assembly unit, restoring the caller's section):

| Macro | Behavior | Register / Flag Preservation |
| --- | --- | --- |
| `PRINT_DEC reg` | Writes signed 64-bit decimal value of `reg` to stdout (no newline). | Preserves all GPRs and the arithmetic flags. |
| `PRINT_HEX reg` | Writes `0x`-prefixed 16-digit uppercase hex value of `reg`. | Preserves all GPRs and the arithmetic flags. |
| `PRINT_STRING label` | Writes NUL-terminated string at `label` to stdout. | Preserves all GPRs and the arithmetic flags. |
| `GET_DEC reg` | Reads optional whitespace, optional `+`/`-`, and decimal digits from stdin (1 byte per `read` syscall) into `reg`. | Preserves all other GPRs and the arithmetic flags. |
| `NEWLINE` | Writes `\n` to stdout. | Preserves all GPRs and the arithmetic flags. |

## Session Persistence & CLI Startup

### Session File (`session.json`)

* **Path:** `$XDG_CONFIG_HOME/ayra-ide/session.json` (fallback: `~/.config/ayra-ide/session.json`, resolved via `os.UserConfigDir()`).
* **Persistence & safety:** Saved atomically with `0600` permissions (parent directories created with `0700`); loaded with a regular-file check and a `1 MiB` size cap. Malformed JSON logs a warning and starts cleanly.
* **Stored fields:** `last_folder` (`string`), `open_tabs` (`[]string`), and `active_tab` (`string`).

### CLI Startup

```bash
ayra-ide [folder|file]
```

* **`ayra-ide <folder>`:** Opens `<folder>` as the workspace root and opens `entry_file` from `.ayra.json` if configured, otherwise the first assembly file in the folder, or a starter scratch tab if there is none.
* **`ayra-ide <file>`:** Opens the file's parent directory as the workspace root and focuses `<file>`. An ELF file is disassembled instead, and no folder is opened; see [Binary analysis](binary-analysis.md#what-is-listed).
* **`ayra-ide` (no arguments):** Restores `last_folder`, `open_tabs`, `active_tab`, and `folds` from `session.json` when the saved folder still exists; otherwise opens the initial scratch tab.

**Close Folder** in the Command Palette closes the workspace and clears these fields, so the next launch starts with the scratch tab.

### Shortcuts

See [Keyboard Shortcuts](shortcuts.md) for every key and the guards that disable it while a prompt or the Settings modal is open.

---

## Managing Files in the Explorer

Right-click a file, a folder or the empty area of the **Files** tab, or press `Shift+F10` (`Ctrl+Shift+F10` in the JetBrains preset) for the focused or active file. Ayra asks for names in a dialog of its own, not in a system dialog, and nothing here ever replaces an existing file.

* **New File…**, **New Folder…** create in the folder you clicked, or in the workspace folder. A new file starts empty.
* **Rename…** changes the name. **Move…** asks for another folder of the workspace, `.` for the workspace folder.
* **Dragging** a file or folder with the mouse moves it too: onto a folder, onto a file to join it in its folder, or onto the empty area for the workspace folder. An outline shows where it will go. `Escape` or another mouse button cancels.
* **Duplicate** copies the file as saved on disk to `name-copy.s`.
* **Delete** asks in a dialog first, then moves the file or folder to the trash with `gio trash`. Where that fails, because `gio` is missing or the disk has no trash, nothing is deleted and Ayra asks whether to delete it permanently. Both questions say when open files have unsaved edits, which are lost. A file you first edit after confirming stays open.
* **Copy Path**, **Copy Relative Path** put the path on the clipboard.

Open tabs, unsaved edits and breakpoints follow a renamed or moved file. So do `entry_file`, `tests_dir` and `include_paths` in `.ayra.json`, unless that file has unsaved edits or is not valid JSON; the Console then names what to change.

`.include`, `%include`, `.incbin` and `incbin` lines that a rename or move would break are rewritten, in the sources that include a moved file and in moved sources. Ayra opens each changed source as a modified tab and lists them in the Console; nothing is written until you save, and until then a build reads the old line from any source other than the one you build. Includes are looked up as a build does it: in the folder of the main source, in the workspace folder, in `include_paths`, then in the `-I` folders of `extra_asm_flags`. Those flags are not changed when such a folder moves. An `incbin` keeps what follows the path. Where main sources share a line and no one path serves all of them, the line is left and the Console names the file, the line and what each one needs. Lines that still find the same file stay as they are. So do names that match no file.

A move reads every assembly source in the folder, also past what the **Files** tab lists, up to 64 MiB of source in the first 200,000 files and folders; sources in folders that the tab leaves out, such as `target` or `node_modules`, count only when they are open. The Console says which sources were not read (the first ten by name) and names each line to check by hand: one that names a moved file by its absolute path, and one whose file name cannot be read from the line, such as one built by a macro or written with a `\` escape. The last kind is named after every move (the first ten one by one), as there is no telling which file it means.

## Choosing Files and Folders

Apart from the Explorer's right-click menu (see [Managing Files in the Explorer](#managing-files-in-the-explorer)), Ayra asks for every file and folder with your desktop's own file dialog, through the XDG desktop portal (`xdg-desktop-portal` with a backend that has a file chooser, such as the GTK or KDE one). Where no portal answers, it uses `zenity` or `kdialog`. With none of them, the Explorer shows an error that says what to install; you can still start Ayra with `ayra-ide <folder>`.

* **Outside the open folder:** opening, creating or saving a file elsewhere opens that file's folder as the workspace, which replaces the open tabs and their breakpoints. Ayra asks first when other tabs have unsaved edits. If you cancel, the file you saved stays on disk as a copy.
* **Rename File…** (Command Palette) keeps the file in the open folder. Use **Save As** to write it elsewhere.
* **Replacing a file:** the dialog asks before replacing one. Ayra refuses when that file is open with unsaved edits.
