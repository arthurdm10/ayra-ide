# Milestone 1: Foundation, Config & Live Theme/Font Engine Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restructure the Go + Gio PoC into the modular `cmd/ayra-ide` + `internal/*` architecture and ship a complete, tested, live-editable configuration, theme, accessibility, and per-section typography engine.

**Architecture:** Headless core packages (`config`, `lang`, `toolchain`, `debug`) have zero `gioui.org` or `gvcode` imports so every engine is unit-testable without a display server. `internal/app` coordinates mutex-guarded runtime state and async goroutines via an injected `invalidate func()` callback. `internal/ui/{theme,components,panels}` renders every IDE region using its own typed `config.FontSection` and live `ResolvedTheme`, including a live Settings modal with instant frame preview and atomic `config.json` persistence.

**Tech Stack:** Go 1.27.5 (`go.mod`, pinned via `mise.toml`), Gio `gioui.org v0.10.3` (`-tags novulkan` on Linux without Vulkan headers), `github.com/oligo/gvcode v0.8.2`, GNU `as`/`nasm` + `ld`, `gdb --interpreter=mi2`.

---

## File Structure

### Created / Modified Files
* `.gitignore` — ignores compiled `./ayra-ide`, coverage profiles, OS/editor artifacts.
* `.golangci.yml` — Go linter configuration compatible with Go 1.26 and `-tags novulkan`.
* `Makefile` — updated build target (`./cmd/ayra-ide`), plus `test`, `test-race`, `vet`, `clean`.
* `internal/config/config.go` — `Config`, `FontSection` (7 typed sections), `FontConfig`, `AccessibilityConfig`, defaults, clamping, XDG path helpers, atomic JSON `Load`/`Save`.
* `internal/config/theme.go` — 5 built-in palettes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom theme JSON loader with path-traversal protection, hex color parser, and `ResolvePalette`.
* `internal/config/config_test.go` — table-driven unit tests for defaults, clamping, atomic save/load, corrupted JSON recovery, high-contrast fallback, custom themes, and token overrides.
* `internal/lang/tokenizer.go` & `internal/lang/tokenizer_test.go` — pure-Go x86-64 Intel & AT&T syntax tokenizer (zero `gvcode`/`gio` imports).
* `internal/toolchain/toolchain.go`, `internal/toolchain/gas_linux.go`, `internal/toolchain/nasm_linux.go`, `internal/toolchain/toolchain_test.go` — `Backend` interface, Linux GAS/NASM/ld builders, timeout runner, integration tests.
* `internal/debug/debug.go`, `internal/debug/gdb_mi.go`, `internal/debug/gdb_mi_test.go` — `Engine` interface, GDB/MI2 session, register/flag/stack/memory parsing + unit & integration tests.
* `internal/app/app.go` & `internal/app/app_test.go` — headless `Controller`, immutable `StateSnapshot`, async build/run/debug & live config updates, unit tests using fake `Backend`/`Engine`.
* `internal/ui/theme/fonts.go` — `FontRegistry` bundling `Go`/`Go Mono` + async Linux system font discovery (`fc-list` / font dirs) + lazy `opentype.ParseCollection` loading.
* `internal/ui/theme/resolver.go` & `internal/ui/theme/resolver_test.go` — `ResolvedTheme`, per-section `SectionTextStyle`, `EditorColorScheme()`, `FocusRingWidth()`.
* `internal/ui/components/primitives.go` — bespoke flat IDE components (buttons with visible focus rings, pills, dividers, steppers, modal overlay).
* `internal/ui/panels/{gutter,toolbar,editor,inspector,console,statusbar,settings,shell}.go` — focused IDE panes reading per-section fonts & live `ResolvedTheme`, plus interactive Settings modal (`Theme`, `High Contrast`, `UI Scale`, per-section `Font Family` & `Font Size`, color overrides).
* `cmd/ayra-ide/main.go` — thin entry point: load config, manual wiring, Gio window loop.
* `docs/configuration.md` & `docs/theming.md` — canonical user documentation for `config.json`, per-section fonts, accessibility, and custom JSON themes.
* `README.md` & `CHANGELOG.md` — updated links and `[Unreleased]` entries.

### Removed PoC Files (Replaced in Task 9)
* `main.go` (moved to `cmd/ayra-ide/main.go`)
* `internal/syntax/x86.go` (replaced by `internal/lang/tokenizer.go`)
* `internal/theme/theme.go` (split into `internal/config/theme.go` + `internal/ui/theme/` + `internal/ui/components/`)
* `internal/debugger/gdb.go` (moved to `internal/debug/`)
* `internal/toolchain/builder.go` & `internal/toolchain/builder_test.go` (replaced by `toolchain.go`, `gas_linux.go`, `nasm_linux.go`, `toolchain_test.go`)
* `internal/ui/app.go` & `internal/ui/gutter.go` (replaced by `internal/app/` + `internal/ui/panels/`)

---

### Task 1: Project Hygiene (`.gitignore`, `.golangci.yml`, `Makefile`)

**Files:**
- Create: `.gitignore`
- Create: `.golangci.yml`
- Modify: `Makefile`

- [ ] **Step 1: Create `.gitignore`**

```gitignore
# Compiled binaries
/ayra-ide
*.exe
*.out
*.test

# Coverage & profiles
coverage.txt
*.prof

# Local IDE / OS files
.DS_Store
.idea/
.vscode/
*.swp
*~
```

- [ ] **Step 2: Create `.golangci.yml`**

```yaml
version: "2"

run:
  timeout: 3m
  build-tags:
    - novulkan

linters:
  default: standard
  enable:
    - bodyclose
    - errname
    - errorlint
    - gocritic
    - misspell
    - nilerr
    - revive
    - unconvert
    - wastedassign
  settings:
    revive:
      rules:
        - name: exported
          disabled: false
```

- [ ] **Step 3: Update `Makefile` (keep root build working until Task 9 switches to `./cmd/ayra-ide`)**

Update `Makefile` to add `test-race` and `lint` targets now; in Task 9 we will switch the `build` target from `.` to `./cmd/ayra-ide`:

```makefile
TAGS := novulkan
BIN  := ayra-ide
PKG  := .

.PHONY: build run test test-race vet lint clean

build:
	go build -tags $(TAGS) -o $(BIN) $(PKG)

run: build
	./$(BIN)

test:
	go test -tags $(TAGS) -v ./...

test-race:
	go test -race -tags $(TAGS) ./...

vet:
	go vet -tags $(TAGS) ./...

lint:
	golangci-lint run

clean:
	rm -f $(BIN)
```

- [ ] **Step 4: Verify `make vet && make test`**

Run: `make vet && make test`
Expected: PASS (`TestBuildRunAndDebugGAS` passes).

---

### Task 2: Headless Config Schema, Validation & Atomic Persistence (`internal/config/config.go`)

**Files:**
- Create: `internal/config/config.go`
- Create: `internal/config/config_test.go`

- [ ] **Step 1: Write the failing unit tests in `internal/config/config_test.go`**

```go
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func TestDefaultConfigAndNormalization(t *testing.T) {
	cfg := config.DefaultConfig()
	if cfg.Theme != "tokyo-night" {
		t.Fatalf("expected default theme tokyo-night, got %q", cfg.Theme)
	}
	for _, sec := range config.AllFontSections() {
		fc := cfg.FontFor(sec)
		if fc.Family == "" || fc.Size < 8 || fc.LineHeight < 1.0 {
			t.Fatalf("invalid default font for %s: %+v", sec, fc)
		}
	}

	// Out-of-range values must clamp cleanly.
	cfg.Accessibility.UIScale = 9.0
	cfg.Accessibility.FocusRingWidthDp = 0
	cfg.SetFont(config.SectionEditor, config.FontConfig{Family: "", Size: 2, LineHeight: 0.2})
	cfg = config.Normalize(cfg)

	if cfg.Accessibility.UIScale != 2.5 {
		t.Fatalf("expected clamped ui_scale 2.5, got %v", cfg.Accessibility.UIScale)
	}
	if cfg.Accessibility.FocusRingWidthDp != 1 {
		t.Fatalf("expected clamped focus_ring_width_dp 1, got %v", cfg.Accessibility.FocusRingWidthDp)
	}
	edFont := cfg.FontFor(config.SectionEditor)
	if edFont.Family != "Go Mono" || edFont.Size != 8.0 || edFont.LineHeight != 1.0 {
		t.Fatalf("unexpected normalized editor font: %+v", edFont)
	}
	if got := cfg.EffectiveFontSize(config.SectionEditor); got != 20.0 {
		t.Fatalf("expected effective font size 8.0*2.5=20.0, got %v", got)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ayra-ide", "config.json")

	want := config.DefaultConfig()
	want.Theme = "gruvbox-dark"
	want.Accessibility.UIScale = 1.25
	want.Accessibility.HighContrast = true
	want.ThemeOverrides["editor_bg"] = "#111213"
	want.SetFont(config.SectionRegisters, config.FontConfig{
		Family:     "JetBrains Mono",
		Size:       15,
		LineHeight: 1.4,
	})

	if err := config.Save(path, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	got, warnings, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if got.Theme != want.Theme || got.Accessibility.UIScale != want.Accessibility.UIScale || !got.Accessibility.HighContrast {
		t.Fatalf("config mismatch: got %+v, want %+v", got, want)
	}
	if got.ThemeOverrides["editor_bg"] != "#111213" {
		t.Fatalf("theme override lost: %+v", got.ThemeOverrides)
	}
	if reg := got.FontFor(config.SectionRegisters); reg.Family != "JetBrains Mono" || reg.Size != 15 {
		t.Fatalf("registers font mismatch: %+v", reg)
	}
}

func TestLoadCorruptedJSONFallsBackToDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, warnings, err := config.Load(path)
	if err != nil {
		t.Fatalf("expected graceful fallback without error, got %v", err)
	}
	if len(warnings) == 0 {
		t.Fatalf("expected warning on corrupted config JSON")
	}
	if got.Theme != config.DefaultConfig().Theme {
		t.Fatalf("expected default theme on fallback, got %q", got.Theme)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan ./internal/config/...`
Expected: FAIL — `package github.com/arthurdm10/ayra-ide/internal/config` has no non-test files.

- [ ] **Step 3: Implement `internal/config/config.go`**

```go
// Package config manages user settings, accessibility options, per-section typography,
// and theme palettes for Ayra IDE. It has zero UI framework imports.
package config

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

// FontSection identifies an independently configurable typography region in the IDE.
type FontSection string

const (
	SectionMenu      FontSection = "menu"
	SectionWorkspace FontSection = "workspace"
	SectionEditor    FontSection = "editor"
	SectionRegisters FontSection = "registers"
	SectionStack     FontSection = "stack"
	SectionMemory    FontSection = "memory"
	SectionConsole   FontSection = "console"
)

// AllFontSections returns the 7 typed typography sections in display order.
func AllFontSections() []FontSection {
	return []FontSection{
		SectionMenu,
		SectionWorkspace,
		SectionEditor,
		SectionRegisters,
		SectionStack,
		SectionMemory,
		SectionConsole,
	}
}

// Label returns a human-readable title for the font section.
func (s FontSection) Label() string {
	switch s {
	case SectionMenu:
		return "Menu & Toolbar"
	case SectionWorkspace:
		return "Workspace Tree"
	case SectionEditor:
		return "Code Editor"
	case SectionRegisters:
		return "Registers & Flags"
	case SectionStack:
		return "Stack Panel"
	case SectionMemory:
		return "Memory / Hex"
	case SectionConsole:
		return "Console & Logs"
	default:
		return string(s)
	}
}

// IsMonospaceDefault reports whether this section defaults to a monospace font.
func (s FontSection) IsMonospaceDefault() bool {
	return s != SectionMenu && s != SectionWorkspace
}

// FontConfig defines typography for a single IDE section.
type FontConfig struct {
	Family     string  `json:"family"`
	Size       float32 `json:"size"`
	LineHeight float32 `json:"line_height"`
}

// FontsConfig stores independent typography for all 7 IDE sections.
type FontsConfig struct {
	Menu      FontConfig `json:"menu"`
	Workspace FontConfig `json:"workspace"`
	Editor    FontConfig `json:"editor"`
	Registers FontConfig `json:"registers"`
	Stack     FontConfig `json:"stack"`
	Memory    FontConfig `json:"memory"`
	Console   FontConfig `json:"console"`
}

// AccessibilityConfig controls global scaling, focus visibility, and contrast mode.
type AccessibilityConfig struct {
	UIScale          float32 `json:"ui_scale"`
	FocusRingWidthDp float32 `json:"focus_ring_width_dp"`
	HighContrast     bool    `json:"high_contrast"`
}

// ToolchainConfig controls assembler defaults and process limits.
type ToolchainConfig struct {
	DefaultAssembler string `json:"default_assembler"`
	RunTimeoutSec    int    `json:"run_timeout_sec"`
}

// EditorConfig controls editing behavior independent of colors and fonts.
type EditorConfig struct {
	TabWidth int  `json:"tab_width"`
	SoftTabs bool `json:"soft_tabs"`
}

// Config is the root persisted user configuration (~/.config/ayra-ide/config.json).
type Config struct {
	Version        int                 `json:"version"`
	Theme          string              `json:"theme"`
	ThemeOverrides map[string]string   `json:"theme_overrides,omitempty"`
	Accessibility  AccessibilityConfig `json:"accessibility"`
	Fonts          FontsConfig         `json:"fonts"`
	Toolchain      ToolchainConfig     `json:"toolchain"`
	Editor         EditorConfig        `json:"editor"`
}

// DefaultConfig returns a complete, valid configuration with sensible defaults.
func DefaultConfig() Config {
	return Config{
		Version:        1,
		Theme:          "tokyo-night",
		ThemeOverrides: map[string]string{},
		Accessibility: AccessibilityConfig{
			UIScale:          1.0,
			FocusRingWidthDp: 2.0,
			HighContrast:     false,
		},
		Fonts: FontsConfig{
			Menu:      FontConfig{Family: "Go", Size: 12.0, LineHeight: 1.30},
			Workspace: FontConfig{Family: "Go", Size: 12.5, LineHeight: 1.35},
			Editor:    FontConfig{Family: "Go Mono", Size: 14.0, LineHeight: 1.45},
			Registers: FontConfig{Family: "Go Mono", Size: 12.5, LineHeight: 1.30},
			Stack:     FontConfig{Family: "Go Mono", Size: 12.0, LineHeight: 1.30},
			Memory:    FontConfig{Family: "Go Mono", Size: 12.0, LineHeight: 1.30},
			Console:   FontConfig{Family: "Go Mono", Size: 12.0, LineHeight: 1.35},
		},
		Toolchain: ToolchainConfig{
			DefaultAssembler: "gas",
			RunTimeoutSec:    5,
		},
		Editor: EditorConfig{
			TabWidth: 4,
			SoftTabs: true,
		},
	}
}

// Clone returns a deep copy of Config safe for mutation without racing readers.
func (c Config) Clone() Config {
	out := c
	if c.ThemeOverrides != nil {
		out.ThemeOverrides = maps.Clone(c.ThemeOverrides)
	} else {
		out.ThemeOverrides = map[string]string{}
	}
	return out
}

// FontFor returns the FontConfig for a given section.
func (c Config) FontFor(sec FontSection) FontConfig {
	switch sec {
	case SectionMenu:
		return c.Fonts.Menu
	case SectionWorkspace:
		return c.Fonts.Workspace
	case SectionEditor:
		return c.Fonts.Editor
	case SectionRegisters:
		return c.Fonts.Registers
	case SectionStack:
		return c.Fonts.Stack
	case SectionMemory:
		return c.Fonts.Memory
	case SectionConsole:
		return c.Fonts.Console
	default:
		return c.Fonts.Editor
	}
}

// SetFont updates the FontConfig for a single section.
func (c *Config) SetFont(sec FontSection, fc FontConfig) {
	switch sec {
	case SectionMenu:
		c.Fonts.Menu = fc
	case SectionWorkspace:
		c.Fonts.Workspace = fc
	case SectionEditor:
		c.Fonts.Editor = fc
	case SectionRegisters:
		c.Fonts.Registers = fc
	case SectionStack:
		c.Fonts.Stack = fc
	case SectionMemory:
		c.Fonts.Memory = fc
	case SectionConsole:
		c.Fonts.Console = fc
	}
}

// EffectiveFontSize returns the section's font size multiplied by Accessibility.UIScale,
// clamped to [8.0, 48.0] sp.
func (c Config) EffectiveFontSize(sec FontSection) float32 {
	raw := c.FontFor(sec).Size * c.Accessibility.UIScale
	return clampFloat32(raw, 8.0, 48.0)
}

// Normalize fills missing fields from defaults and clamps out-of-range numeric settings.
func Normalize(cfg Config) Config {
	def := DefaultConfig()
	if cfg.Version <= 0 {
		cfg.Version = def.Version
	}
	cfg.Theme = cmp.Or(cfg.Theme, def.Theme)
	if cfg.ThemeOverrides == nil {
		cfg.ThemeOverrides = map[string]string{}
	}

	if cfg.Accessibility.UIScale <= 0 {
		cfg.Accessibility.UIScale = def.Accessibility.UIScale
	}
	cfg.Accessibility.UIScale = clampFloat32(cfg.Accessibility.UIScale, 0.75, 2.5)
	if cfg.Accessibility.FocusRingWidthDp <= 0 {
		cfg.Accessibility.FocusRingWidthDp = 1.0
	}
	cfg.Accessibility.FocusRingWidthDp = clampFloat32(cfg.Accessibility.FocusRingWidthDp, 1.0, 4.0)

	for _, sec := range AllFontSections() {
		fc := cfg.FontFor(sec)
		df := def.FontFor(sec)
		fc.Family = cmp.Or(fc.Family, df.Family)
		if fc.Size <= 0 {
			fc.Size = df.Size
		}
		fc.Size = clampFloat32(fc.Size, 8.0, 48.0)
		if fc.LineHeight <= 0 {
			fc.LineHeight = df.LineHeight
		}
		fc.LineHeight = clampFloat32(fc.LineHeight, 1.0, 2.5)
		cfg.SetFont(sec, fc)
	}

	cfg.Toolchain.DefaultAssembler = cmp.Or(cfg.Toolchain.DefaultAssembler, def.Toolchain.DefaultAssembler)
	if cfg.Toolchain.RunTimeoutSec <= 0 {
		cfg.Toolchain.RunTimeoutSec = def.Toolchain.RunTimeoutSec
	}
	cfg.Toolchain.RunTimeoutSec = min(max(cfg.Toolchain.RunTimeoutSec, 1), 120)

	if cfg.Editor.TabWidth <= 0 {
		cfg.Editor.TabWidth = def.Editor.TabWidth
	}
	cfg.Editor.TabWidth = min(max(cfg.Editor.TabWidth, 1), 16)

	return cfg
}

// DefaultPaths resolves the user config.json path and custom themes directory using XDG defaults.
func DefaultPaths() (configPath, themesDir string, err error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", "", fmt.Errorf("resolve user config dir: %w", err)
	}
	root := filepath.Join(base, "ayra-ide")
	return filepath.Join(root, "config.json"), filepath.Join(root, "themes"), nil
}

// Load reads and normalizes config.json. Missing or malformed files fall back to defaults
// with non-fatal warnings so the IDE never fails to start.
func Load(path string) (Config, []string, error) {
	def := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return def, nil, nil
		}
		return def, []string{fmt.Sprintf("could not read %s: %v (using defaults)", path, err)}, nil
	}

	cfg := DefaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return def, []string{fmt.Sprintf("malformed config %s: %v (using defaults)", path, err)}, nil
	}
	return Normalize(cfg), nil, nil
}

// Save writes cfg to path atomically (temp file -> fsync -> rename).
func Save(path string, cfg Config) error {
	cfg = Normalize(cfg)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	data, err := json.Marshal(&cfg, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp config: %w", err)
	}
	cleanup = false
	return nil
}

func clampFloat32(v, lo, hi float32) float32 {
	return min(max(v, lo), hi)
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -tags novulkan -v ./internal/config/...`
Expected: PASS (3 tests passing).

---

### Task 3: Built-In Palettes, High-Contrast Presets, Custom Themes & Token Overrides (`internal/config/theme.go`)

**Files:**
- Create: `internal/config/theme.go`
- Create: `internal/config/theme_test.go`

- [ ] **Step 1: Write the failing unit tests in `internal/config/theme_test.go`**

```go
package config_test

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
)

func TestParseAndFormatHexColor(t *testing.T) {
	c, err := config.ParseHexColor("#7aa2f7")
	if err != nil {
		t.Fatalf("ParseHexColor failed: %v", err)
	}
	want := color.NRGBA{R: 0x7a, G: 0xa2, B: 0xf7, A: 0xff}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
	if got := config.FormatHexColor(c); got != "#7aa2f7" {
		t.Fatalf("FormatHexColor got %q, want #7aa2f7", got)
	}

	cAlpha, err := config.ParseHexColor("#33467cc0")
	if err != nil {
		t.Fatalf("ParseHexColor alpha failed: %v", err)
	}
	if cAlpha.A != 0xc0 {
		t.Fatalf("expected alpha 0xc0, got %x", cAlpha.A)
	}
	if got := config.FormatHexColor(cAlpha); got != "#33467cc0" {
		t.Fatalf("FormatHexColor alpha got %q", got)
	}

	if _, err := config.ParseHexColor("not-a-color"); err == nil {
		t.Fatalf("expected error for invalid hex color")
	}
}

func TestResolvePaletteHighContrastAndOverrides(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Theme = "paper-light"
	cfg.Accessibility.HighContrast = true
	cfg.ThemeOverrides["accent"] = "#ff00aa"

	pal, warnings := config.ResolvePalette(cfg, t.TempDir())
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if pal.ID != "high-contrast-light" {
		t.Fatalf("expected high-contrast-light fallback for light theme, got %q", pal.ID)
	}
	if pal.Accent != (color.NRGBA{R: 0xff, G: 0x00, B: 0xaa, A: 0xff}) {
		t.Fatalf("expected accent override applied, got %+v", pal.Accent)
	}
}

func TestCustomThemeFileAndPathTraversalGuard(t *testing.T) {
	themesDir := t.TempDir()
	customJSON := `{"name":"Solar","dark":true,"colors":{"bg":"#002b36","accent":"#268bd2"}}`
	if err := os.WriteFile(filepath.Join(themesDir, "solar.json"), []byte(customJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	names := config.ListThemes(themesDir)
	if !slices.Contains(names, "solar") || !slices.Contains(names, "high-contrast-dark") {
		t.Fatalf("expected solar and high-contrast-dark in %v", names)
	}

	cfg := config.DefaultConfig()
	cfg.Theme = "solar"
	pal, warnings := config.ResolvePalette(cfg, themesDir)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if pal.Name != "Solar" || pal.Bg != (color.NRGBA{R: 0x00, G: 0x2b, B: 0x36, A: 0xff}) {
		t.Fatalf("unexpected custom palette: %+v", pal)
	}

	// Path traversal attempt must fail safely and fall back to default.
	cfg.Theme = "../etc/passwd"
	pal, warnings = config.ResolvePalette(cfg, themesDir)
	if len(warnings) == 0 || pal.ID != "tokyo-night" {
		t.Fatalf("expected safe fallback for traversal theme name, got pal=%q warnings=%v", pal.ID, warnings)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan ./internal/config/...`
Expected: FAIL — `ParseHexColor`, `ResolvePalette`, `ListThemes` undefined.

- [ ] **Step 3: Implement `internal/config/theme.go`**

```go
package config

import (
	"encoding/json/v2"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Palette holds all semantic color tokens for the IDE chrome, debugger, and syntax highlighting.
type Palette struct {
	ID   string
	Name string
	Dark bool

	// Chrome & surfaces
	Bg           color.NRGBA
	PanelBg      color.NRGBA
	HeaderBg     color.NRGBA
	EditorBg     color.NRGBA
	SelectionBg  color.NRGBA
	ActiveLineBg color.NRGBA
	Border       color.NRGBA

	// Text
	Text      color.NRGBA
	TextMuted color.NRGBA
	LineNum   color.NRGBA

	// Semantic accents & accessibility
	Accent        color.NRGBA
	Success       color.NRGBA
	Warning       color.NRGBA
	Danger        color.NRGBA
	RegChanged    color.NRGBA
	FlagOnBg      color.NRGBA
	FlagOnFg      color.NRGBA
	FlagOffBg     color.NRGBA
	FlagOffFg     color.NRGBA
	ActiveRIPBg   color.NRGBA
	BreakpointDot color.NRGBA
	FocusRing     color.NRGBA

	// x86-64 syntax tokens
	Mnemonic  color.NRGBA
	Register  color.NRGBA
	Directive color.NRGBA
	Label     color.NRGBA
	Number    color.NRGBA
	String    color.NRGBA
	Comment   color.NRGBA
}

// CustomThemeFile is the JSON structure loaded from ~/.config/ayra-ide/themes/<id>.json.
type CustomThemeFile struct {
	Name   string            `json:"name"`
	Dark   bool              `json:"dark"`
	Base   string            `json:"base,omitempty"`
	Colors map[string]string `json:"colors"`
}

var builtinThemeOrder = []string{
	"tokyo-night",
	"gruvbox-dark",
	"paper-light",
	"high-contrast-dark",
	"high-contrast-light",
}

// BuiltinPalette returns a built-in Palette by ID.
func BuiltinPalette(id string) (Palette, bool) {
	switch id {
	case "tokyo-night":
		return tokyoNight(), true
	case "gruvbox-dark":
		return gruvboxDark(), true
	case "paper-light":
		return paperLight(), true
	case "high-contrast-dark":
		return highContrastDark(), true
	case "high-contrast-light":
		return highContrastLight(), true
	default:
		return Palette{}, false
	}
}

// ListThemes returns all built-in theme IDs followed by sorted custom theme IDs found in themesDir.
func ListThemes(themesDir string) []string {
	out := slices.Clone(builtinThemeOrder)
	if themesDir == "" {
		return out
	}
	entries, err := os.ReadDir(themesDir)
	if err != nil {
		return out
	}
	var custom []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && isSafeThemeID(id) && !slices.Contains(out, id) {
			custom = append(custom, id)
		}
	}
	slices.Sort(custom)
	return append(out, custom...)
}

// PaletteKeys returns all supported token override keys in deterministic order.
func PaletteKeys() []string {
	return []string{
		"bg", "panel_bg", "header_bg", "editor_bg", "selection_bg", "active_line_bg", "border",
		"text", "text_muted", "line_num",
		"accent", "success", "warning", "danger", "reg_changed",
		"flag_on_bg", "flag_on_fg", "flag_off_bg", "flag_off_fg",
		"active_rip_bg", "breakpoint_dot", "focus_ring",
		"mnemonic", "register", "directive", "label", "number", "string", "comment",
	}
}

// ResolvePalette loads the configured theme (built-in or custom JSON), applies high-contrast
// substitution if enabled, and merges valid theme_overrides.
func ResolvePalette(cfg Config, themesDir string) (Palette, []string) {
	var warnings []string
	pal, ok := BuiltinPalette(cfg.Theme)
	if !ok {
		if loaded, w, found := loadCustomTheme(cfg.Theme, themesDir); found {
			pal = loaded
			warnings = append(warnings, w...)
		} else {
			warnings = append(warnings, w...)
			pal = tokyoNight()
		}
	}

	if cfg.Accessibility.HighContrast && !strings.HasPrefix(pal.ID, "high-contrast-") {
		if pal.Dark {
			pal = highContrastDark()
		} else {
			pal = highContrastLight()
		}
	}

	for key, hexStr := range cfg.ThemeOverrides {
		if err := applyToken(&pal, key, hexStr); err != nil {
			warnings = append(warnings, fmt.Sprintf("theme override %q: %v", key, err))
		}
	}
	return pal, warnings
}

// TokenHex reads the current hex value of a named palette token.
func (p Palette) TokenHex(key string) string {
	ptr := tokenPtr(&p, key)
	if ptr == nil {
		return ""
	}
	return FormatHexColor(*ptr)
}

func loadCustomTheme(id, themesDir string) (Palette, []string, bool) {
	if !isSafeThemeID(id) {
		return Palette{}, []string{fmt.Sprintf("invalid theme name %q (falling back to tokyo-night)", id)}, false
	}
	if themesDir == "" {
		return Palette{}, []string{fmt.Sprintf("unknown theme %q (falling back to tokyo-night)", id)}, false
	}
	path := filepath.Join(themesDir, id+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return Palette{}, []string{fmt.Sprintf("theme %q not found: %v", id, err)}, false
	}
	var tf CustomThemeFile
	if err := json.Unmarshal(raw, &tf); err != nil {
		return Palette{}, []string{fmt.Sprintf("parse theme %q: %v", id, err)}, false
	}

	base, ok := BuiltinPalette(tf.Base)
	if !ok {
		if tf.Dark {
			base = tokyoNight()
		} else {
			base = paperLight()
		}
	}
	base.ID = id
	base.Dark = tf.Dark
	if tf.Name != "" {
		base.Name = tf.Name
	} else {
		base.Name = id
	}

	var warnings []string
	for key, hexStr := range tf.Colors {
		if err := applyToken(&base, key, hexStr); err != nil {
			warnings = append(warnings, fmt.Sprintf("theme %q key %q: %v", id, key, err))
		}
	}
	return base, warnings, true
}

func isSafeThemeID(id string) bool {
	if id == "" || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// ParseHexColor parses #RRGGBB or #RRGGBBAA into color.NRGBA.
func ParseHexColor(s string) (color.NRGBA, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 && len(s) != 8 {
		return color.NRGBA{}, fmt.Errorf("expected 6 or 8 hex digits, got %q", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("invalid hex %q: %w", s, err)
	}
	if len(s) == 6 {
		return color.NRGBA{
			R: uint8(v >> 16),
			G: uint8(v >> 8),
			B: uint8(v),
			A: 0xff,
		}, nil
	}
	return color.NRGBA{
		R: uint8(v >> 24),
		G: uint8(v >> 16),
		B: uint8(v >> 8),
		A: uint8(v),
	}, nil
}

// FormatHexColor formats a color.NRGBA as #rrggbb (when opaque) or #rrggbbaa.
func FormatHexColor(c color.NRGBA) string {
	if c.A == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

func applyToken(p *Palette, key, hexStr string) error {
	ptr := tokenPtr(p, key)
	if ptr == nil {
		return fmt.Errorf("unknown token key %q", key)
	}
	c, err := ParseHexColor(hexStr)
	if err != nil {
		return err
	}
	*ptr = c
	return nil
}

func tokenPtr(p *Palette, key string) *color.NRGBA {
	switch key {
	case "bg":
		return &p.Bg
	case "panel_bg":
		return &p.PanelBg
	case "header_bg":
		return &p.HeaderBg
	case "editor_bg":
		return &p.EditorBg
	case "selection_bg":
		return &p.SelectionBg
	case "active_line_bg":
		return &p.ActiveLineBg
	case "border":
		return &p.Border
	case "text":
		return &p.Text
	case "text_muted":
		return &p.TextMuted
	case "line_num":
		return &p.LineNum
	case "accent":
		return &p.Accent
	case "success":
		return &p.Success
	case "warning":
		return &p.Warning
	case "danger":
		return &p.Danger
	case "reg_changed":
		return &p.RegChanged
	case "flag_on_bg":
		return &p.FlagOnBg
	case "flag_on_fg":
		return &p.FlagOnFg
	case "flag_off_bg":
		return &p.FlagOffBg
	case "flag_off_fg":
		return &p.FlagOffFg
	case "active_rip_bg":
		return &p.ActiveRIPBg
	case "breakpoint_dot":
		return &p.BreakpointDot
	case "focus_ring":
		return &p.FocusRing
	case "mnemonic":
		return &p.Mnemonic
	case "register":
		return &p.Register
	case "directive":
		return &p.Directive
	case "label":
		return &p.Label
	case "number":
		return &p.Number
	case "string":
		return &p.String
	case "comment":
		return &p.Comment
	default:
		return nil
	}
}

func rgb(r, g, b uint8) color.NRGBA      { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
func rgba(r, g, b, a uint8) color.NRGBA  { return color.NRGBA{R: r, G: g, B: b, A: a} }

func tokyoNight() Palette {
	return Palette{
		ID:            "tokyo-night",
		Name:          "Tokyo Night",
		Dark:          true,
		Bg:            rgb(0x16, 0x16, 0x1e),
		PanelBg:       rgb(0x1a, 0x1b, 0x26),
		HeaderBg:      rgb(0x1f, 0x23, 0x35),
		EditorBg:      rgb(0x1a, 0x1b, 0x26),
		SelectionBg:   rgba(0x33, 0x46, 0x7c, 0xc0),
		ActiveLineBg:  rgba(0x29, 0x2e, 0x42, 0x90),
		Border:        rgb(0x29, 0x2e, 0x42),
		Text:          rgb(0xc0, 0xca, 0xf5),
		TextMuted:     rgb(0x73, 0x7a, 0xa2),
		LineNum:       rgb(0x56, 0x5f, 0x89),
		Accent:        rgb(0x7a, 0xa2, 0xf7),
		Success:       rgb(0x9e, 0xce, 0x6a),
		Warning:       rgb(0xe0, 0xaf, 0x68),
		Danger:        rgb(0xf7, 0x76, 0x8e),
		RegChanged:    rgb(0xff, 0x9e, 0x64),
		FlagOnBg:      rgba(0x9e, 0xce, 0x6a, 0x35),
		FlagOnFg:      rgb(0x9e, 0xce, 0x6a),
		FlagOffBg:     rgb(0x24, 0x28, 0x3b),
		FlagOffFg:     rgb(0x73, 0x7a, 0xa2),
		ActiveRIPBg:   rgba(0xe0, 0xaf, 0x68, 0x38),
		BreakpointDot: rgb(0xf7, 0x76, 0x8e),
		FocusRing:     rgb(0x7d, 0xcf, 0xff),
		Mnemonic:      rgb(0x7a, 0xa2, 0xf7),
		Register:      rgb(0xf7, 0x76, 0x8e),
		Directive:     rgb(0xbb, 0x9a, 0xf7),
		Label:         rgb(0xe0, 0xaf, 0x68),
		Number:        rgb(0xff, 0x9e, 0x64),
		String:        rgb(0x9e, 0xce, 0x6a),
		Comment:       rgb(0x56, 0x5f, 0x89),
	}
}

func gruvboxDark() Palette {
	return Palette{
		ID:            "gruvbox-dark",
		Name:          "Gruvbox Dark",
		Dark:          true,
		Bg:            rgb(0x1d, 0x20, 0x21),
		PanelBg:       rgb(0x28, 0x28, 0x28),
		HeaderBg:      rgb(0x32, 0x30, 0x2f),
		EditorBg:      rgb(0x28, 0x28, 0x28),
		SelectionBg:   rgba(0x50, 0x49, 0x45, 0xd0),
		ActiveLineBg:  rgba(0x3c, 0x38, 0x36, 0x90),
		Border:        rgb(0x3c, 0x38, 0x36),
		Text:          rgb(0xeb, 0xdb, 0xb2),
		TextMuted:     rgb(0xa8, 0x99, 0x84),
		LineNum:       rgb(0x7c, 0x6f, 0x64),
		Accent:        rgb(0x83, 0xa5, 0x98),
		Success:       rgb(0xb8, 0xbb, 0x26),
		Warning:       rgb(0xfa, 0xbd, 0x2f),
		Danger:        rgb(0xfb, 0x49, 0x34),
		RegChanged:    rgb(0xfe, 0x80, 0x19),
		FlagOnBg:      rgba(0xb8, 0xbb, 0x26, 0x35),
		FlagOnFg:      rgb(0xb8, 0xbb, 0x26),
		FlagOffBg:     rgb(0x32, 0x30, 0x2f),
		FlagOffFg:     rgb(0x92, 0x83, 0x74),
		ActiveRIPBg:   rgba(0xfa, 0xbd, 0x2f, 0x38),
		BreakpointDot: rgb(0xfb, 0x49, 0x34),
		FocusRing:     rgb(0xfa, 0xbd, 0x2f),
		Mnemonic:      rgb(0x83, 0xa5, 0x98),
		Register:      rgb(0xfb, 0x49, 0x34),
		Directive:     rgb(0xd3, 0x86, 0x9b),
		Label:         rgb(0xfa, 0xbd, 0x2f),
		Number:        rgb(0xfe, 0x80, 0x19),
		String:        rgb(0xb8, 0xbb, 0x26),
		Comment:       rgb(0x92, 0x83, 0x74),
	}
}

func paperLight() Palette {
	return Palette{
		ID:            "paper-light",
		Name:          "Paper Light",
		Dark:          false,
		Bg:            rgb(0xf3, 0xf4, 0xf6),
		PanelBg:       rgb(0xff, 0xff, 0xff),
		HeaderBg:      rgb(0xea, 0xec, 0xf0),
		EditorBg:      rgb(0xff, 0xff, 0xff),
		SelectionBg:   rgba(0x3b, 0x82, 0xf6, 0x35),
		ActiveLineBg:  rgba(0xe5, 0xe7, 0xeb, 0x90),
		Border:        rgb(0xd1, 0xd5, 0xdb),
		Text:          rgb(0x1f, 0x29, 0x37),
		TextMuted:     rgb(0x4b, 0x55, 0x63),
		LineNum:       rgb(0x6b, 0x72, 0x80),
		Accent:        rgb(0x25, 0x63, 0xeb),
		Success:       rgb(0x15, 0x80, 0x3d),
		Warning:       rgb(0xb4, 0x53, 0x09),
		Danger:        rgb(0xdc, 0x26, 0x26),
		RegChanged:    rgb(0xc2, 0x41, 0x0c),
		FlagOnBg:      rgba(0x16, 0xa3, 0x4a, 0x25),
		FlagOnFg:      rgb(0x15, 0x80, 0x3d),
		FlagOffBg:     rgb(0xf3, 0xf4, 0xf6),
		FlagOffFg:     rgb(0x6b, 0x72, 0x80),
		ActiveRIPBg:   rgba(0xf5, 0x9e, 0x0b, 0x30),
		BreakpointDot: rgb(0xdc, 0x26, 0x26),
		FocusRing:     rgb(0x1d, 0x4e, 0xd8),
		Mnemonic:      rgb(0x1d, 0x4e, 0xd8),
		Register:      rgb(0xb9, 0x1c, 0x1c),
		Directive:     rgb(0x6d, 0x28, 0xd9),
		Label:         rgb(0x92, 0x40, 0x0e),
		Number:        rgb(0x9a, 0x34, 0x12),
		String:        rgb(0x15, 0x80, 0x3d),
		Comment:       rgb(0x4b, 0x55, 0x63),
	}
}

func highContrastDark() Palette {
	return Palette{
		ID:            "high-contrast-dark",
		Name:          "High Contrast Dark",
		Dark:          true,
		Bg:            rgb(0x00, 0x00, 0x00),
		PanelBg:       rgb(0x00, 0x00, 0x00),
		HeaderBg:      rgb(0x12, 0x12, 0x12),
		EditorBg:      rgb(0x00, 0x00, 0x00),
		SelectionBg:   rgba(0x00, 0x90, 0xff, 0x80),
		ActiveLineBg:  rgba(0x30, 0x30, 0x30, 0xc0),
		Border:        rgb(0x9a, 0x9a, 0x9a),
		Text:          rgb(0xff, 0xff, 0xff),
		TextMuted:     rgb(0xd4, 0xd4, 0xd4),
		LineNum:       rgb(0xbd, 0xbd, 0xbd),
		Accent:        rgb(0x66, 0xd9, 0xff),
		Success:       rgb(0x73, 0xff, 0x73),
		Warning:       rgb(0xff, 0xdf, 0x00),
		Danger:        rgb(0xff, 0x66, 0x66),
		RegChanged:    rgb(0xff, 0xb3, 0x47),
		FlagOnBg:      rgb(0x00, 0x55, 0x00),
		FlagOnFg:      rgb(0xff, 0xff, 0xff),
		FlagOffBg:     rgb(0x1e, 0x1e, 0x1e),
		FlagOffFg:     rgb(0xd4, 0xd4, 0xd4),
		ActiveRIPBg:   rgba(0xff, 0xdf, 0x00, 0x40),
		BreakpointDot: rgb(0xff, 0x33, 0x33),
		FocusRing:     rgb(0xff, 0xdf, 0x00),
		Mnemonic:      rgb(0x66, 0xd9, 0xff),
		Register:      rgb(0xff, 0x80, 0xab),
		Directive:     rgb(0xe0, 0x99, 0xff),
		Label:         rgb(0xff, 0xdf, 0x00),
		Number:        rgb(0xff, 0xb3, 0x47),
		String:        rgb(0x73, 0xff, 0x73),
		Comment:       rgb(0xb8, 0xb8, 0xb8),
	}
}

func highContrastLight() Palette {
	return Palette{
		ID:            "high-contrast-light",
		Name:          "High Contrast Light",
		Dark:          false,
		Bg:            rgb(0xff, 0xff, 0xff),
		PanelBg:       rgb(0xff, 0xff, 0xff),
		HeaderBg:      rgb(0xf0, 0xf0, 0xf0),
		EditorBg:      rgb(0xff, 0xff, 0xff),
		SelectionBg:   rgba(0x00, 0x50, 0xd8, 0x40),
		ActiveLineBg:  rgba(0xd9, 0xe8, 0xff, 0xa0),
		Border:        rgb(0x00, 0x00, 0x00),
		Text:          rgb(0x00, 0x00, 0x00),
		TextMuted:     rgb(0x26, 0x26, 0x26),
		LineNum:       rgb(0x33, 0x33, 0x33),
		Accent:        rgb(0x00, 0x3b, 0xb3),
		Success:       rgb(0x00, 0x61, 0x00),
		Warning:       rgb(0x8a, 0x3b, 0x00),
		Danger:        rgb(0xb3, 0x00, 0x00),
		RegChanged:    rgb(0x9e, 0x2a, 0x00),
		FlagOnBg:      rgb(0x00, 0x61, 0x00),
		FlagOnFg:      rgb(0xff, 0xff, 0xff),
		FlagOffBg:     rgb(0xe6, 0xe6, 0xe6),
		FlagOffFg:     rgb(0x1f, 0x1f, 0x1f),
		ActiveRIPBg:   rgba(0xff, 0xbf, 0x00, 0x45),
		BreakpointDot: rgb(0xc4, 0x00, 0x00),
		FocusRing:     rgb(0x00, 0x3b, 0xb3),
		Mnemonic:      rgb(0x00, 0x3b, 0xb3),
		Register:      rgb(0x9e, 0x00, 0x2e),
		Directive:     rgb(0x5b, 0x00, 0xa3),
		Label:         rgb(0x7a, 0x32, 0x00),
		Number:        rgb(0x8a, 0x28, 0x00),
		String:        rgb(0x00, 0x5c, 0x1f),
		Comment:       rgb(0x33, 0x33, 0x33),
	}
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -tags novulkan -v ./internal/config/...`
Expected: PASS (all 6 tests passing).

---

### Task 4: Pure-Go x86-64 Language Package (`internal/lang/tokenizer.go`)

**Files:**
- Create: `internal/lang/tokenizer.go`
- Create: `internal/lang/tokenizer_test.go`

- [ ] **Step 1: Write the failing unit tests in `internal/lang/tokenizer_test.go`**

```go
package lang_test

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/lang"
)

func TestTokenizeX86(t *testing.T) {
	src := ".intel_syntax noprefix\n_start:\n    mov rax, 0x10 ; set rax\n    movq %rbx, %rcx\n"
	tokens := lang.TokenizeX86(src)
	if len(tokens) == 0 {
		t.Fatal("expected tokens, got none")
	}

	runes := []rune(src)
	find := func(text string, want lang.TokenKind) bool {
		for _, tok := range tokens {
			if string(runes[tok.Start:tok.End]) == text && tok.Kind == want {
				return true
			}
		}
		return false
	}

	checks := []struct {
		text string
		kind lang.TokenKind
	}{
		{".intel_syntax", lang.TokenDirective},
		{"noprefix", lang.TokenDirective},
		{"_start:", lang.TokenLabel},
		{"mov", lang.TokenMnemonic},
		{"rax", lang.TokenRegister},
		{"0x10", lang.TokenNumber},
		{"; set rax", lang.TokenComment},
		{"%rbx", lang.TokenRegister},
	}
	for _, tc := range checks {
		if !find(tc.text, tc.kind) {
			t.Errorf("missing expected token %q with kind %v", tc.text, tc.kind)
		}
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan ./internal/lang/...`
Expected: FAIL — package has no non-test files.

- [ ] **Step 3: Implement `internal/lang/tokenizer.go` (pure Go, zero UI imports)**

```go
// Package lang provides pure-Go x86-64 assembly language analysis (tokenization,
// symbol/section indexing, and ISA documentation) with zero UI dependencies.
package lang

import (
	"strings"
	"unicode"
)

// TokenKind classifies a lexical token in x86-64 assembly source.
type TokenKind uint8

const (
	TokenMnemonic TokenKind = iota + 1
	TokenRegister
	TokenDirective
	TokenLabel
	TokenNumber
	TokenString
	TokenComment
)

// Token represents a half-open rune range [Start, End) in the source buffer.
type Token struct {
	Start int
	End   int
	Kind  TokenKind
}

var registers = map[string]struct{}{
	"rax": {}, "rbx": {}, "rcx": {}, "rdx": {}, "rsi": {}, "rdi": {}, "rbp": {}, "rsp": {},
	"r8": {}, "r9": {}, "r10": {}, "r11": {}, "r12": {}, "r13": {}, "r14": {}, "r15": {}, "rip": {},
	"eax": {}, "ebx": {}, "ecx": {}, "edx": {}, "esi": {}, "edi": {}, "ebp": {}, "esp": {},
	"r8d": {}, "r9d": {}, "r10d": {}, "r11d": {}, "r12d": {}, "r13d": {}, "r14d": {}, "r15d": {}, "eip": {},
	"ax": {}, "bx": {}, "cx": {}, "dx": {}, "si": {}, "di": {}, "bp": {}, "sp": {},
	"r8w": {}, "r9w": {}, "r10w": {}, "r11w": {}, "r12w": {}, "r13w": {}, "r14w": {}, "r15w": {},
	"al": {}, "ah": {}, "bl": {}, "bh": {}, "cl": {}, "ch": {}, "dl": {}, "dh": {},
	"sil": {}, "dil": {}, "bpl": {}, "spl": {},
	"r8b": {}, "r9b": {}, "r10b": {}, "r11b": {}, "r12b": {}, "r13b": {}, "r14b": {}, "r15b": {},
	"xmm0": {}, "xmm1": {}, "xmm2": {}, "xmm3": {}, "xmm4": {}, "xmm5": {}, "xmm6": {}, "xmm7": {},
	"xmm8": {}, "xmm9": {}, "xmm10": {}, "xmm11": {}, "xmm12": {}, "xmm13": {}, "xmm14": {}, "xmm15": {},
	"ymm0": {}, "ymm1": {}, "ymm2": {}, "ymm3": {}, "ymm4": {}, "ymm5": {}, "ymm6": {}, "ymm7": {},
	"ymm8": {}, "ymm9": {}, "ymm10": {}, "ymm11": {}, "ymm12": {}, "ymm13": {}, "ymm14": {}, "ymm15": {},
}

var mnemonics = map[string]struct{}{
	"mov": {}, "movb": {}, "movw": {}, "movl": {}, "movq": {},
	"movzx": {}, "movsx": {}, "movsxd": {}, "lea": {}, "leaq": {}, "xchg": {}, "cmove": {}, "cmovne": {},
	"push": {}, "pushq": {}, "pop": {}, "popq": {}, "pushfq": {}, "popfq": {},
	"add": {}, "addq": {}, "sub": {}, "subq": {}, "inc": {}, "dec": {}, "neg": {},
	"mul": {}, "imul": {}, "div": {}, "idiv": {}, "cqo": {}, "cdq": {},
	"and": {}, "or": {}, "xor": {}, "xorq": {}, "not": {}, "shl": {}, "shr": {}, "sar": {}, "sal": {}, "rol": {}, "ror": {},
	"cmp": {}, "cmpq": {}, "test": {}, "bt": {}, "bts": {}, "btr": {},
	"jmp": {}, "je": {}, "jz": {}, "jne": {}, "jnz": {}, "jg": {}, "jge": {}, "jl": {}, "jle": {},
	"ja": {}, "jae": {}, "jb": {}, "jbe": {}, "js": {}, "jns": {}, "jo": {}, "jno": {}, "loop": {},
	"call": {}, "callq": {}, "ret": {}, "retq": {}, "syscall": {}, "sysenter": {}, "int": {}, "nop": {}, "hlt": {}, "leave": {},
	"rep": {}, "movsb": {}, "movsq": {}, "stosb": {}, "stosq": {}, "scasb": {},
	"movaps": {}, "movups": {}, "movdqa": {}, "movdqu": {}, "addps": {}, "addpd": {}, "addss": {}, "addsd": {},
	"subps": {}, "mulps": {}, "divps": {}, "pxor": {}, "vaddps": {}, "vmovaps": {},
}

var directives = map[string]struct{}{
	"section": {}, "segment": {}, "global": {}, "extern": {}, "default": {}, "rel": {},
	"bits": {}, "use64": {}, "equ": {}, "db": {}, "dw": {}, "dd": {}, "dq": {},
	"resb": {}, "resw": {}, "resd": {}, "resq": {}, "times": {}, "byte": {}, "word": {}, "dword": {}, "qword": {}, "ptr": {},
	"noprefix": {},
}

// TokenizeX86 scans Intel or AT&T x86-64 assembly source into UI-agnostic syntax tokens.
func TokenizeX86(src string) []Token {
	runes := []rune(src)
	n := len(runes)
	tokens := make([]Token, 0, n/8)

	i := 0
	for i < n {
		r := runes[i]

		if r == ';' || r == '#' || (r == '/' && i+1 < n && runes[i+1] == '/') {
			start := i
			for i < n && runes[i] != '\n' {
				i++
			}
			tokens = append(tokens, Token{Start: start, End: i, Kind: TokenComment})
			continue
		}

		if r == '"' || r == '\'' {
			quote := r
			start := i
			i++
			for i < n && runes[i] != '\n' {
				if runes[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if runes[i] == quote {
					i++
					break
				}
				i++
			}
			tokens = append(tokens, Token{Start: start, End: i, Kind: TokenString})
			continue
		}

		if unicode.IsDigit(r) {
			start := i
			for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_') {
				i++
			}
			tokens = append(tokens, Token{Start: start, End: i, Kind: TokenNumber})
			continue
		}

		if unicode.IsLetter(r) || r == '_' || r == '.' || r == '%' {
			start := i
			i++
			for i < n && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_' || runes[i] == '.') {
				i++
			}
			lower := strings.ToLower(string(runes[start:i]))

			if i < n && runes[i] == ':' {
				i++
				tokens = append(tokens, Token{Start: start, End: i, Kind: TokenLabel})
				continue
			}

			if regName, ok := strings.CutPrefix(lower, "%"); ok {
				if _, exists := registers[regName]; exists {
					tokens = append(tokens, Token{Start: start, End: i, Kind: TokenRegister})
				}
				continue
			}

			if strings.HasPrefix(lower, ".") {
				tokens = append(tokens, Token{Start: start, End: i, Kind: TokenDirective})
				continue
			}

			if _, ok := registers[lower]; ok {
				tokens = append(tokens, Token{Start: start, End: i, Kind: TokenRegister})
			} else if _, ok := mnemonics[lower]; ok {
				tokens = append(tokens, Token{Start: start, End: i, Kind: TokenMnemonic})
			} else if _, ok := directives[lower]; ok {
				tokens = append(tokens, Token{Start: start, End: i, Kind: TokenDirective})
			}
			continue
		}

		i++
	}

	return tokens
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -tags novulkan -v ./internal/lang/...`
Expected: PASS.

---

### Task 5: Headless Toolchain & Debug Interfaces (`internal/toolchain` & `internal/debug`)

**Files:**
- Create: `internal/toolchain/toolchain.go`
- Create: `internal/toolchain/gas_linux.go`
- Create: `internal/toolchain/nasm_linux.go`
- Create: `internal/toolchain/toolchain_test.go`
- Create: `internal/debug/debug.go`
- Create: `internal/debug/gdb_mi.go`
- Create: `internal/debug/gdb_mi_test.go`

- [ ] **Step 1: Create `internal/toolchain/toolchain.go`, `gas_linux.go`, and `nasm_linux.go`**

`internal/toolchain/toolchain.go`:
```go
// Package toolchain defines assembler/linker backends and binary execution for x86-64.
// OS-specific assemblers sit behind Backend so Windows/macOS targets plug in cleanly later.
package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// Kind identifies an assembler backend.
type Kind string

const (
	KindGAS  Kind = "gas"
	KindNASM Kind = "nasm"
)

// BuildRequest describes a single assemble-and-link invocation.
type BuildRequest struct {
	Source    string
	ExtraAsm  []string
	ExtraLink []string
}

// BuildResult captures output paths and metadata from a build.
type BuildResult struct {
	Assembler  Kind
	WorkDir    string
	SourcePath string
	BinaryPath string
	BinarySize int64
	BuildLog   string
	BuildTime  time.Duration
}

// RunResult captures stdout, stderr, exit status, and elapsed duration from running a binary.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
	TimedOut bool
}

// Backend abstracts an x86-64 assembler + linker toolchain.
type Backend interface {
	Kind() Kind
	Available() bool
	Build(ctx context.Context, req BuildRequest) (*BuildResult, error)
}

// Run executes a built binary directly (never via a shell) with a hard timeout.
func Run(parent context.Context, binaryPath string, timeout time.Duration) (*RunResult, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(ctx, binaryPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := &RunResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}

	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		return nil, fmt.Errorf("exec binary: %w", err)
	}
	return res, nil
}

// DefaultSource returns a starter Linux x86-64 program for kind.
func DefaultSource(kind Kind) string {
	if kind == KindNASM {
		return `; Linux x86-64 (NASM Intel syntax)
; Click Run to execute, or Debug + Step to inspect live registers & RFLAGS!

section .data
    msg db "Hello from x86-64 Assembly!", 10
    len equ $ - msg

section .text
    global _start

_start:
    xor rax, rax
    mov rcx, 5
.sum_loop:
    add rax, rcx
    dec rcx
    jnz .sum_loop

    push rax

    mov rax, 1
    mov rdi, 1
    lea rsi, [rel msg]
    mov rdx, len
    syscall

    pop rdi
    mov rax, 60
    syscall
`
	}

	return `# Linux x86-64 (GNU Assembler — Intel syntax)
# Click Run to execute, or Debug + Step to inspect live registers & RFLAGS!

.intel_syntax noprefix

.section .data
msg:
    .ascii "Hello from x86-64 Assembly!\n"
    len = . - msg

.section .text
.global _start

_start:
    # Sum 1..5 into RAX (result = 15 = 0x0F)
    xor rax, rax
    mov rcx, 5
sum_loop:
    add rax, rcx
    dec rcx
    jnz sum_loop

    # Push result on stack so it appears in the Stack panel
    push rax

    # write(1, msg, len)
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + msg]
    mov rdx, len
    syscall

    pop rdi                 # exit code = 15 (0x0F)
    mov rax, 60             # sys_exit
    syscall
`
}
```

`internal/toolchain/gas_linux.go`:
```go
package toolchain

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// GASBackend assembles x86-64 ELF64 binaries using GNU `as` and `ld`.
type GASBackend struct{}

// NewLinuxBackends returns all Linux x86-64 backends available on PATH.
func NewLinuxBackends() []Backend {
	candidates := []Backend{GASBackend{}, NASMBackend{}}
	var avail []Backend
	for _, b := range candidates {
		if b.Available() {
			avail = append(avail, b)
		}
	}
	return avail
}

func (GASBackend) Kind() Kind { return KindGAS }

func (GASBackend) Available() bool {
	_, errAs := exec.LookPath("as")
	_, errLd := exec.LookPath("ld")
	return errAs == nil && errLd == nil
}

func (GASBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindGAS, ".s", req, func(objPath, srcPath string) (string, []string) {
		args := append([]string{"--64", "-g", "-o", objPath}, req.ExtraAsm...)
		return "as", append(args, srcPath)
	})
}

func buildELF64(
	ctx context.Context,
	kind Kind,
	ext string,
	req BuildRequest,
	asmArgs func(objPath, srcPath string) (string, []string),
) (*BuildResult, error) {
	start := time.Now()
	workDir, err := os.MkdirTemp("", "ayra-ide-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	srcPath := filepath.Join(workDir, "main"+ext)
	objPath := filepath.Join(workDir, "main.o")
	binPath := filepath.Join(workDir, "main")

	if err := os.WriteFile(srcPath, []byte(req.Source), 0o600); err != nil {
		return nil, fmt.Errorf("write source: %w", err)
	}

	bin, args := asmArgs(objPath, srcPath)
	asmCmd := exec.CommandContext(ctx, bin, args...)
	var asmOut bytes.Buffer
	asmCmd.Stdout = &asmOut
	asmCmd.Stderr = &asmOut
	if err := asmCmd.Run(); err != nil {
		return &BuildResult{
			Assembler:  kind,
			WorkDir:    workDir,
			SourcePath: srcPath,
			BuildLog:   asmOut.String(),
			BuildTime:  time.Since(start),
		}, fmt.Errorf("assemble failed: %w", err)
	}

	ldArgs := append([]string{"-o", binPath}, req.ExtraLink...)
	ldArgs = append(ldArgs, objPath)
	ldCmd := exec.CommandContext(ctx, "ld", ldArgs...)
	var ldOut bytes.Buffer
	ldCmd.Stdout = &ldOut
	ldCmd.Stderr = &ldOut
	if err := ldCmd.Run(); err != nil {
		return &BuildResult{
			Assembler:  kind,
			WorkDir:    workDir,
			SourcePath: srcPath,
			BuildLog:   asmOut.String() + ldOut.String(),
			BuildTime:  time.Since(start),
		}, fmt.Errorf("link failed: %w", err)
	}

	var size int64
	if st, err := os.Stat(binPath); err == nil {
		size = st.Size()
	}
	return &BuildResult{
		Assembler:  kind,
		WorkDir:    workDir,
		SourcePath: srcPath,
		BinaryPath: binPath,
		BinarySize: size,
		BuildLog:   asmOut.String() + ldOut.String(),
		BuildTime:  time.Since(start),
	}, nil
}
```

`internal/toolchain/nasm_linux.go`:
```go
package toolchain

import (
	"context"
	"os/exec"
)

// NASMBackend assembles x86-64 ELF64 binaries using `nasm` and `ld`.
type NASMBackend struct{}

func (NASMBackend) Kind() Kind { return KindNASM }

func (NASMBackend) Available() bool {
	_, errNasm := exec.LookPath("nasm")
	_, errLd := exec.LookPath("ld")
	return errNasm == nil && errLd == nil
}

func (NASMBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindNASM, ".asm", req, func(objPath, srcPath string) (string, []string) {
		args := append([]string{"-f", "elf64", "-g", "-F", "dwarf", "-o", objPath}, req.ExtraAsm...)
		return "nasm", append(args, srcPath)
	})
}
```

- [ ] **Step 2: Create `internal/debug/debug.go` and `internal/debug/gdb_mi.go`**

`internal/debug/debug.go`:
```go
// Package debug defines the debugger Engine interface and x86-64 machine state snapshots.
// It has zero UI framework imports so debugging backends are testable headlessly.
package debug

import "context"

// RegisterEntry represents one x86-64 register and whether it changed on the last step.
type RegisterEntry struct {
	Name    string
	Value   uint64
	Changed bool
}

// FlagEntry represents a decoded bit from RFLAGS.
type FlagEntry struct {
	Name    string
	Bit     uint
	Set     bool
	Changed bool
}

// StackSlot represents one 8-byte slot on the stack relative to RSP.
type StackSlot struct {
	Offset  int
	Address uint64
	Value   uint64
}

// Snapshot is an immutable capture of CPU and process state after a stop event.
type Snapshot struct {
	Running    bool
	Exited     bool
	ExitCode   int
	Line       int
	RIP        uint64
	RSP        uint64
	RBP        uint64
	Registers  []RegisterEntry
	Flags      []FlagEntry
	Stack      []StackSlot
	StopReason string
	TargetOut  string
}

// LaunchSpec configures a debug session launch.
type LaunchSpec struct {
	BinaryPath  string
	SourcePath  string
	Breakpoints []int // 1-based source line numbers
}

// Engine abstracts an instruction-level debugger backend (GDB/MI2 on Linux, LLDB/DAP later).
type Engine interface {
	Available() bool
	Start(ctx context.Context, spec LaunchSpec) (Snapshot, error)
	StepInstruction() (Snapshot, error)
	NextInstruction() (Snapshot, error)
	Continue() (Snapshot, error)
	ReadMemory(addr uint64, length int) ([]byte, error)
	Stop()
}
```

`internal/debug/gdb_mi.go`:
```go
package debug

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var displayRegOrder = []string{
	"rax", "rbx", "rcx", "rdx",
	"rsi", "rdi", "rbp", "rsp",
	"r8", "r9", "r10", "r11",
	"r12", "r13", "r14", "r15",
	"rip",
}

var flagDefs = []struct {
	name string
	bit  uint
}{
	{"CF", 0}, {"PF", 2}, {"AF", 4}, {"ZF", 6}, {"SF", 7}, {"DF", 10}, {"OF", 11},
}

// GDBEngine implements Engine using `gdb --interpreter=mi2`.
type GDBEngine struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	scanner  *bufio.Scanner
	token    int
	regNames []string
	prevRegs map[string]uint64
	prevFlag uint64
	hasPrev  bool
	active   bool
}

// NewGDBEngine constructs a reusable GDB/MI2 Engine.
func NewGDBEngine() *GDBEngine {
	return &GDBEngine{}
}

func (g *GDBEngine) Available() bool {
	_, err := exec.LookPath("gdb")
	return err == nil
}

func (g *GDBEngine) Start(ctx context.Context, spec LaunchSpec) (Snapshot, error) {
	g.Stop()

	g.mu.Lock()
	defer g.mu.Unlock()

	cmd := exec.CommandContext(ctx, "gdb", "--interpreter=mi2", "--quiet", "--nx", spec.BinaryPath)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Snapshot{}, fmt.Errorf("gdb stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Snapshot{}, fmt.Errorf("gdb stdout pipe: %w", err)
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return Snapshot{}, fmt.Errorf("start gdb: %w", err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	g.cmd = cmd
	g.stdin = stdin
	g.scanner = sc
	g.token = 0
	g.prevRegs = make(map[string]uint64)
	g.prevFlag = 0
	g.hasPrev = false
	g.active = true

	if _, _, err := g.readUntilPromptLocked(); err != nil {
		g.stopLocked()
		return Snapshot{}, fmt.Errorf("gdb startup: %w", err)
	}

	regRes, _, err := g.commandLocked("-data-list-register-names")
	if err != nil {
		g.stopLocked()
		return Snapshot{}, fmt.Errorf("list register names: %w", err)
	}
	g.regNames = parseQuotedList(regRes)

	if _, _, err := g.commandLocked("-break-insert _start"); err != nil {
		_, _, _ = g.commandLocked("-break-insert main")
	}
	for _, line := range spec.Breakpoints {
		if line > 0 {
			_, _, _ = g.commandLocked(fmt.Sprintf("-break-insert %s:%d", spec.SourcePath, line))
		}
	}

	snap, err := g.execAndWaitLocked("-exec-run")
	if err != nil {
		g.stopLocked()
		return Snapshot{}, err
	}
	return snap, nil
}

func (g *GDBEngine) StepInstruction() (Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return Snapshot{}, errors.New("debug session not active")
	}
	return g.execAndWaitLocked("-exec-step-instruction")
}

func (g *GDBEngine) NextInstruction() (Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return Snapshot{}, errors.New("debug session not active")
	}
	return g.execAndWaitLocked("-exec-next-instruction")
}

func (g *GDBEngine) Continue() (Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return Snapshot{}, errors.New("debug session not active")
	}
	return g.execAndWaitLocked("-exec-continue")
}

func (g *GDBEngine) ReadMemory(addr uint64, length int) ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.active {
		return nil, errors.New("debug session not active")
	}
	if length <= 0 || length > 4096 {
		return nil, fmt.Errorf("invalid memory read length %d", length)
	}
	res, _, err := g.commandLocked(fmt.Sprintf("-data-read-memory-bytes 0x%x %d", addr, length))
	if err != nil {
		return nil, err
	}
	hexData := extractField(res, "contents")
	if hexData == "" {
		return nil, errors.New("empty memory response")
	}
	return hex.DecodeString(hexData)
}

func (g *GDBEngine) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stopLocked()
}

func (g *GDBEngine) stopLocked() {
	if !g.active {
		return
	}
	g.active = false
	if g.stdin != nil {
		_, _ = io.WriteString(g.stdin, "-gdb-exit\n")
		_ = g.stdin.Close()
		g.stdin = nil
	}
	if g.cmd != nil && g.cmd.Process != nil {
		_ = g.cmd.Process.Kill()
		_ = g.cmd.Wait()
		g.cmd = nil
	}
}

func (g *GDBEngine) commandLocked(mi string) (resultLine, targetOut string, err error) {
	g.token++
	tok := strconv.Itoa(g.token)
	if _, err := fmt.Fprintf(g.stdin, "%s%s\n", tok, mi); err != nil {
		return "", "", err
	}
	lines, out, err := g.readUntilPromptLocked()
	if err != nil {
		return "", out, err
	}
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, tok+"^"); ok {
			if strings.HasPrefix(rest, "error") {
				return rest, out, errors.New(extractField(rest, "msg"))
			}
			return rest, out, nil
		}
	}
	return "", out, nil
}

func (g *GDBEngine) execAndWaitLocked(mi string) (Snapshot, error) {
	g.token++
	tok := strconv.Itoa(g.token)
	if _, err := fmt.Fprintf(g.stdin, "%s%s\n", tok, mi); err != nil {
		return Snapshot{}, err
	}

	var stoppedLine string
	var targetBuf strings.Builder

	for g.scanner.Scan() {
		line := strings.TrimRight(g.scanner.Text(), "\r\n")
		if msg, ok := strings.CutPrefix(line, "@"); ok {
			targetBuf.WriteString(unquoteMI(msg))
			continue
		}
		if strings.HasPrefix(line, tok+"^error") {
			return Snapshot{}, errors.New(extractField(line, "msg"))
		}
		if strings.HasPrefix(line, "*stopped") {
			stoppedLine = line
			for g.scanner.Scan() {
				if strings.TrimSpace(g.scanner.Text()) == "(gdb)" {
					break
				}
			}
			break
		}
	}
	if err := g.scanner.Err(); err != nil {
		return Snapshot{}, err
	}
	if stoppedLine == "" {
		return Snapshot{Exited: true, StopReason: "eof"}, nil
	}

	reason := extractField(stoppedLine, "reason")
	snap := Snapshot{
		Running:    true,
		StopReason: reason,
		TargetOut:  targetBuf.String(),
	}

	if strings.HasPrefix(reason, "exited") {
		snap.Running = false
		snap.Exited = true
		if codeStr := extractField(stoppedLine, "exit-code"); codeStr != "" {
			if v, err := strconv.ParseInt(codeStr, 0, 64); err == nil {
				snap.ExitCode = int(v)
			}
		}
		return snap, nil
	}

	if lineStr := extractField(stoppedLine, "line"); lineStr != "" {
		if n, err := strconv.Atoi(lineStr); err == nil {
			snap.Line = n
		}
	}

	regLine, _, err := g.commandLocked("-data-list-register-values x")
	if err == nil {
		raw := parseRegisterValues(regLine, g.regNames)
		for _, name := range displayRegOrder {
			val := raw[name]
			snap.Registers = append(snap.Registers, RegisterEntry{
				Name:    strings.ToUpper(name),
				Value:   val,
				Changed: g.hasPrev && g.prevRegs[name] != val,
			})
		}
		snap.RIP = raw["rip"]
		snap.RSP = raw["rsp"]
		snap.RBP = raw["rbp"]

		eflags := raw["eflags"]
		for _, fd := range flagDefs {
			isSet := ((eflags >> fd.bit) & 1) == 1
			wasSet := ((g.prevFlag >> fd.bit) & 1) == 1
			snap.Flags = append(snap.Flags, FlagEntry{
				Name:    fd.name,
				Bit:     fd.bit,
				Set:     isSet,
				Changed: g.hasPrev && isSet != wasSet,
			})
		}
		g.prevRegs = raw
		g.prevFlag = eflags
		g.hasPrev = true
	}

	if snap.RSP != 0 {
		memLine, _, err := g.commandLocked("-data-read-memory-bytes $rsp 80")
		if err == nil {
			if hexData := extractField(memLine, "contents"); hexData != "" {
				if rawBytes, err := hex.DecodeString(hexData); err == nil {
					for off := 0; off+8 <= len(rawBytes); off += 8 {
						snap.Stack = append(snap.Stack, StackSlot{
							Offset:  off,
							Address: snap.RSP + uint64(off),
							Value:   binary.LittleEndian.Uint64(rawBytes[off : off+8]),
						})
					}
				}
			}
		}
	}

	return snap, nil
}

func (g *GDBEngine) readUntilPromptLocked() (lines []string, targetOut string, err error) {
	var out strings.Builder
	for g.scanner.Scan() {
		l := strings.TrimRight(g.scanner.Text(), "\r\n")
		if strings.TrimSpace(l) == "(gdb)" {
			return lines, out.String(), nil
		}
		if msg, ok := strings.CutPrefix(l, "@"); ok {
			out.WriteString(unquoteMI(msg))
			continue
		}
		lines = append(lines, l)
	}
	if err := g.scanner.Err(); err != nil {
		return lines, out.String(), err
	}
	return lines, out.String(), io.EOF
}

var (
	reQuoted  = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	reRegPair = regexp.MustCompile(`\{number="(\d+)",value="([^"]+)"\}`)
)

func parseQuotedList(line string) []string {
	matches := reQuoted.FindAllStringSubmatch(line, -1)
	res := make([]string, 0, len(matches))
	for _, m := range matches {
		res = append(res, m[1])
	}
	return res
}

func parseRegisterValues(line string, names []string) map[string]uint64 {
	res := make(map[string]uint64)
	for _, m := range reRegPair.FindAllStringSubmatch(line, -1) {
		idx, err := strconv.Atoi(m[1])
		if err != nil || idx < 0 || idx >= len(names) || names[idx] == "" {
			continue
		}
		valStr := strings.TrimPrefix(m[2], "0x")
		if v, err := strconv.ParseUint(valStr, 16, 64); err == nil {
			res[names[idx]] = v
		}
	}
	return res
}

func extractField(line, key string) string {
	needle := key + `="`
	idx := strings.Index(line, needle)
	if idx < 0 {
		return ""
	}
	var b strings.Builder
	for i := idx + len(needle); i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) {
			i++
			switch line[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(line[i])
			}
			continue
		}
		if line[i] == '"' {
			break
		}
		b.WriteByte(line[i])
	}
	return b.String()
}

func unquoteMI(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return strings.Trim(s, `"`)
}
```

- [ ] **Step 3: Write tests in `internal/toolchain/toolchain_test.go` and `internal/debug/gdb_mi_test.go`**

`internal/toolchain/toolchain_test.go`:
```go
package toolchain_test

import (
	"testing"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestGASBackendBuildAndRun(t *testing.T) {
	b := toolchain.GASBackend{}
	if !b.Available() {
		t.Skip("as/ld not available")
	}

	br, err := b.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if err != nil {
		t.Fatalf("Build failed: %v\n%s", err, br.BuildLog)
	}
	if br.BinarySize <= 0 {
		t.Fatalf("expected non-zero binary size")
	}

	rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rr.Stdout != "Hello from x86-64 Assembly!\n" || rr.ExitCode != 15 {
		t.Fatalf("unexpected run result: stdout=%q exit=%d", rr.Stdout, rr.ExitCode)
	}
}
```

`internal/debug/gdb_mi_test.go`:
```go
package debug_test

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

func TestGDBEngineStepAndReadMemory(t *testing.T) {
	b := toolchain.GASBackend{}
	eng := debug.NewGDBEngine()
	if !b.Available() || !eng.Available() {
		t.Skip("as/ld/gdb not available")
	}

	br, err := b.Build(t.Context(), toolchain.BuildRequest{
		Source: toolchain.DefaultSource(toolchain.KindGAS),
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	snap, err := eng.Start(t.Context(), debug.LaunchSpec{
		BinaryPath: br.BinaryPath,
		SourcePath: br.SourcePath,
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer eng.Stop()

	if !snap.Running || snap.RIP == 0 || len(snap.Registers) == 0 || len(snap.Stack) == 0 {
		t.Fatalf("incomplete initial snapshot: %+v", snap)
	}

	mem, err := eng.ReadMemory(snap.RSP, 16)
	if err != nil || len(mem) != 16 {
		t.Fatalf("ReadMemory failed: len=%d err=%v", len(mem), err)
	}

	if _, err := eng.StepInstruction(); err != nil {
		t.Fatalf("step 1 failed: %v", err)
	}
	snap2, err := eng.StepInstruction()
	if err != nil {
		t.Fatalf("step 2 failed: %v", err)
	}
	var gotRCX uint64
	for _, r := range snap2.Registers {
		if r.Name == "RCX" {
			gotRCX = r.Value
		}
	}
	if gotRCX != 5 {
		t.Fatalf("expected RCX=5 after mov rcx, 5, got %d", gotRCX)
	}

	endSnap, err := eng.Continue()
	if err != nil || !endSnap.Exited || endSnap.ExitCode != 15 {
		t.Fatalf("expected clean exit 15, got snap=%+v err=%v", endSnap, err)
	}
}
```

- [ ] **Step 4: Run tests with `-race`**

Run: `go test -race -tags novulkan -v ./internal/toolchain/... ./internal/debug/...`
Expected: PASS with zero race warnings.

---

### Task 6: Thin App Coordinator (`internal/app/app.go`)

**Files:**
- Create: `internal/app/app.go`
- Create: `internal/app/app_test.go`

- [ ] **Step 1: Write the failing unit tests in `internal/app/app_test.go`**

```go
package app_test

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

type fakeBackend struct{}

func (fakeBackend) Kind() toolchain.Kind { return toolchain.KindGAS }
func (fakeBackend) Available() bool      { return true }
func (fakeBackend) Build(context.Context, toolchain.BuildRequest) (*toolchain.BuildResult, error) {
	return &toolchain.BuildResult{Assembler: toolchain.KindGAS, BinarySize: 4096}, nil
}

type fakeEngine struct{}

func (fakeEngine) Available() bool { return true }
func (fakeEngine) Start(context.Context, debug.LaunchSpec) (debug.Snapshot, error) {
	return debug.Snapshot{Running: true, Line: 10, RIP: 0x401000}, nil
}
func (fakeEngine) StepInstruction() (debug.Snapshot, error) {
	return debug.Snapshot{Running: true, Line: 11, RIP: 0x401003}, nil
}
func (fakeEngine) NextInstruction() (debug.Snapshot, error) {
	return debug.Snapshot{Running: true, Line: 12, RIP: 0x401006}, nil
}
func (fakeEngine) Continue() (debug.Snapshot, error) {
	return debug.Snapshot{Exited: true, ExitCode: 0}, nil
}
func (fakeEngine) ReadMemory(uint64, int) ([]byte, error) { return make([]byte, 16), nil }
func (fakeEngine) Stop()                                  {}

func TestControllerConfigUpdateAndPersistence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	var invalidations atomic.Int32

	ctrl := app.NewController(
		config.DefaultConfig(),
		cfgPath,
		filepath.Join(dir, "themes"),
		[]toolchain.Backend{fakeBackend{}},
		fakeEngine{},
		func() { invalidations.Add(1) },
	)
	defer ctrl.Close()

	ctrl.UpdateConfig(func(c *config.Config) {
		c.Theme = "high-contrast-dark"
		c.SetFont(config.SectionConsole, config.FontConfig{Family: "Go Mono", Size: 16, LineHeight: 1.4})
	})

	snap := ctrl.Snapshot()
	if snap.Config.Theme != "high-contrast-dark" {
		t.Fatalf("expected updated theme, got %q", snap.Config.Theme)
	}
	if snap.Config.FontFor(config.SectionConsole).Size != 16 {
		t.Fatalf("expected console font size 16, got %v", snap.Config.FontFor(config.SectionConsole).Size)
	}
	if invalidations.Load() == 0 {
		t.Fatalf("expected invalidate callback to fire on config change")
	}

	reloaded, _, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.Theme != "high-contrast-dark" || reloaded.FontFor(config.SectionConsole).Size != 16 {
		t.Fatalf("persisted config mismatch: %+v", reloaded)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan ./internal/app/...`
Expected: FAIL — `internal/app` has no non-test files.

- [ ] **Step 3: Implement `internal/app/app.go`**

```go
// Package app coordinates Ayra IDE runtime state, configuration persistence, and async
// toolchain/debugger workers. It notifies the UI exclusively via an invalidate callback.
package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// StateSnapshot is an immutable snapshot read by Gio panels during each frame.
type StateSnapshot struct {
	Config        config.Config
	ConfigVersion uint64
	Assembler     toolchain.Kind
	AssemblerList []toolchain.Kind
	ShowDecimal   bool
	Busy          bool
	Debugging     bool
	DebugAvail    bool
	StatusKind    string // "idle", "ok", "warn", "err"
	StatusText    string
	BinarySize    int64
	ActiveLine    int // 1-based active debug line
	Breakpoints   []int
	Logs          []string
	Debug         debug.Snapshot
}

// Controller owns mutex-protected IDE state and runs blocking operations asynchronously.
type Controller struct {
	mu           sync.Mutex
	cfg          config.Config
	cfgVersion   uint64
	cfgPath      string
	themesDir    string
	backends     []toolchain.Backend
	backendIdx   int
	dbg          debug.Engine
	invalidate   func()
	showDecimal  bool
	busy         bool
	debugging    bool
	statusKind   string
	statusText   string
	binarySize   int64
	breakpoints  map[int]bool // 0-based line numbers
	logs         []string
	debugSnap    debug.Snapshot
}

// NewController constructs a Controller with manually wired backends and a UI invalidate hook.
func NewController(
	cfg config.Config,
	cfgPath, themesDir string,
	backends []toolchain.Backend,
	dbg debug.Engine,
	invalidate func(),
) *Controller {
	if invalidate == nil {
		invalidate = func() {}
	}
	idx := 0
	for i, b := range backends {
		if string(b.Kind()) == cfg.Toolchain.DefaultAssembler {
			idx = i
			break
		}
	}

	kinds := make([]toolchain.Kind, 0, len(backends))
	for _, b := range backends {
		kinds = append(kinds, b.Kind())
	}

	return &Controller{
		cfg:         config.Normalize(cfg),
		cfgVersion:  1,
		cfgPath:     cfgPath,
		themesDir:   themesDir,
		backends:    backends,
		backendIdx:  idx,
		dbg:         dbg,
		invalidate:  invalidate,
		statusKind:  "idle",
		statusText:  "Ready",
		breakpoints: make(map[int]bool),
		logs: []string{
			"Ayra IDE — Linux x86-64 (Go + Gio)",
			fmt.Sprintf("Detected assemblers: %v | GDB available: %v", kinds, dbg != nil && dbg.Available()),
			"Tip: Click Settings to customize theme colors & per-section fonts live.",
		},
	}
}

// ThemesDir returns the configured custom themes directory path.
func (c *Controller) ThemesDir() string { return c.themesDir }

// Snapshot returns a copy of current state safe for lock-free rendering.
func (c *Controller) Snapshot() StateSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	kinds := make([]toolchain.Kind, 0, len(c.backends))
	for _, b := range c.backends {
		kinds = append(kinds, b.Kind())
	}
	var currentKind toolchain.Kind = toolchain.KindGAS
	if len(c.backends) > 0 {
		currentKind = c.backends[c.backendIdx].Kind()
	}

	bps := make([]int, 0, len(c.breakpoints))
	for ln := range c.breakpoints {
		bps = append(bps, ln+1)
	}
	slices.Sort(bps)

	return StateSnapshot{
		Config:        c.cfg.Clone(),
		ConfigVersion: c.cfgVersion,
		Assembler:     currentKind,
		AssemblerList: kinds,
		ShowDecimal:   c.showDecimal,
		Busy:          c.busy,
		Debugging:     c.debugging,
		DebugAvail:    c.dbg != nil && c.dbg.Available(),
		StatusKind:    c.statusKind,
		StatusText:    c.statusText,
		BinarySize:    c.binarySize,
		ActiveLine:    c.debugSnap.Line,
		Breakpoints:   bps,
		Logs:          slices.Clone(c.logs),
		Debug:         c.debugSnap,
	}
}

// UpdateConfig mutates the live Config, increments ConfigVersion, persists atomically,
// and triggers a UI redraw.
func (c *Controller) UpdateConfig(fn func(*config.Config)) {
	c.mu.Lock()
	next := c.cfg.Clone()
	fn(&next)
	c.cfg = config.Normalize(next)
	c.cfgVersion++
	toSave := c.cfg.Clone()
	path := c.cfgPath
	c.mu.Unlock()

	if path != "" {
		if err := config.Save(path, toSave); err != nil {
			c.AppendLog("[config] save failed: " + err.Error())
		}
	}
	c.invalidate()
}

// AppendLog appends lines to the console ring buffer and invalidates the UI.
func (c *Controller) AppendLog(lines ...string) {
	c.mu.Lock()
	c.logs = append(c.logs, lines...)
	if len(c.logs) > 400 {
		c.logs = c.logs[len(c.logs)-400:]
	}
	c.mu.Unlock()
	c.invalidate()
}

// ClearLogs empties the console output buffer.
func (c *Controller) ClearLogs() {
	c.mu.Lock()
	c.logs = nil
	c.mu.Unlock()
	c.invalidate()
}

// ToggleRegisterDecimal toggles HEX vs DEC display for registers.
func (c *Controller) ToggleRegisterDecimal() {
	c.mu.Lock()
	c.showDecimal = !c.showDecimal
	c.mu.Unlock()
	c.invalidate()
}

// ToggleBreakpoint toggles a 0-based source line breakpoint.
func (c *Controller) ToggleBreakpoint(line0 int) {
	if line0 < 0 {
		return
	}
	c.mu.Lock()
	if c.breakpoints[line0] {
		delete(c.breakpoints, line0)
	} else {
		c.breakpoints[line0] = true
	}
	c.mu.Unlock()
	c.invalidate()
}

// HasBreakpoint reports whether 0-based line0 currently has a breakpoint.
func (c *Controller) HasBreakpoint(line0 int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.breakpoints[line0]
}

// CycleAssembler switches between available assembler backends and returns the new kind.
func (c *Controller) CycleAssembler() (toolchain.Kind, bool) {
	c.StopDebug()
	c.mu.Lock()
	if len(c.backends) <= 1 {
		var k toolchain.Kind = toolchain.KindGAS
		if len(c.backends) == 1 {
			k = c.backends[0].Kind()
		}
		c.mu.Unlock()
		return k, false
	}
	c.backendIdx = (c.backendIdx + 1) % len(c.backends)
	k := c.backends[c.backendIdx].Kind()
	c.mu.Unlock()
	c.AppendLog("Switched assembler to " + strings.ToUpper(string(k)))
	return k, true
}

// RunBuildAndExec assembles, links, and executes src asynchronously.
func (c *Controller) RunBuildAndExec(src string) {
	c.mu.Lock()
	if c.busy || len(c.backends) == 0 {
		c.mu.Unlock()
		return
	}
	c.busy = true
	backend := c.backends[c.backendIdx]
	timeout := time.Duration(c.cfg.Toolchain.RunTimeoutSec) * time.Second
	c.mu.Unlock()

	c.StopDebug()
	c.setStatus("warn", "Building...")

	go func() {
		defer c.clearBusy()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		br, err := backend.Build(ctx, toolchain.BuildRequest{Source: src})
		if err != nil {
			c.setStatus("err", "Build failed")
			c.AppendLog("── BUILD ERROR ──")
			if br != nil && br.BuildLog != "" {
				c.appendMultiline("", br.BuildLog)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}

		c.mu.Lock()
		c.binarySize = br.BinarySize
		c.mu.Unlock()

		c.AppendLog(fmt.Sprintf("── Built %s (%d bytes) in %v ──", strings.ToUpper(string(backend.Kind())), br.BinarySize, br.BuildTime.Round(time.Millisecond)))
		rr, err := toolchain.Run(context.Background(), br.BinaryPath, timeout)
		if err != nil {
			c.setStatus("err", "Run error")
			c.AppendLog("exec error: " + err.Error())
			return
		}
		if rr.Stdout != "" {
			c.appendMultiline("stdout │ ", rr.Stdout)
		}
		if rr.Stderr != "" {
			c.appendMultiline("stderr │ ", rr.Stderr)
		}
		if rr.TimedOut {
			c.setStatus("err", fmt.Sprintf("Timed out (%v)", timeout))
			c.AppendLog("[run] killed after timeout")
			return
		}
		c.setStatus("ok", fmt.Sprintf("Exited %d (%v)", rr.ExitCode, rr.Duration.Round(time.Microsecond)))
		c.AppendLog(fmt.Sprintf("[run] exit code = %d (0x%X) in %v", rr.ExitCode, rr.ExitCode, rr.Duration.Round(time.Microsecond)))
	}()
}

// StartDebug builds src with debug symbols and starts an instruction-level debug session.
func (c *Controller) StartDebug(src string) {
	c.mu.Lock()
	if c.dbg == nil || !c.dbg.Available() {
		c.mu.Unlock()
		c.setStatus("err", "gdb not found on PATH")
		c.AppendLog("[debug] gdb is not installed")
		return
	}
	if c.busy || len(c.backends) == 0 {
		c.mu.Unlock()
		return
	}
	c.busy = true
	backend := c.backends[c.backendIdx]
	bps := make([]int, 0, len(c.breakpoints))
	for ln := range c.breakpoints {
		bps = append(bps, ln+1)
	}
	slices.Sort(bps)
	c.mu.Unlock()

	c.StopDebug()
	c.setStatus("warn", "Starting GDB...")

	go func() {
		defer c.clearBusy()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		br, err := backend.Build(ctx, toolchain.BuildRequest{Source: src})
		if err != nil {
			c.setStatus("err", "Build failed")
			if br != nil && br.BuildLog != "" {
				c.appendMultiline("", br.BuildLog)
			} else {
				c.AppendLog(err.Error())
			}
			return
		}

		snap, err := c.dbg.Start(context.Background(), debug.LaunchSpec{
			BinaryPath:  br.BinaryPath,
			SourcePath:  br.SourcePath,
			Breakpoints: bps,
		})
		if err != nil {
			c.setStatus("err", "GDB start failed")
			c.AppendLog("[debug] " + err.Error())
			return
		}

		c.mu.Lock()
		c.binarySize = br.BinarySize
		c.debugging = snap.Running
		c.debugSnap = snap
		c.mu.Unlock()

		c.setStatus("warn", fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP))
		c.AppendLog(fmt.Sprintf("[debug] paused at _start (line %d, RIP=0x%016x)", snap.Line, snap.RIP))
	}()
}

// StepDebug executes "si", "ni", or "continue" on the active debug session.
func (c *Controller) StepDebug(action string) {
	c.mu.Lock()
	if !c.debugging || c.busy || c.dbg == nil {
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()

	go func() {
		defer c.clearBusy()
		var (
			snap debug.Snapshot
			err  error
		)
		switch action {
		case "si":
			snap, err = c.dbg.StepInstruction()
		case "ni":
			snap, err = c.dbg.NextInstruction()
		case "continue":
			snap, err = c.dbg.Continue()
		default:
			return
		}
		if err != nil {
			c.setStatus("err", "Step error")
			c.AppendLog("[debug] " + err.Error())
			return
		}
		if snap.TargetOut != "" {
			c.appendMultiline("stdout │ ", snap.TargetOut)
		}

		c.mu.Lock()
		c.debugSnap = snap
		c.debugging = snap.Running && !snap.Exited
		c.mu.Unlock()

		if snap.Exited {
			c.dbg.Stop()
			c.setStatus("ok", fmt.Sprintf("Process exited (%d)", snap.ExitCode))
			c.AppendLog(fmt.Sprintf("[debug] exited with code %d (0x%X)", snap.ExitCode, snap.ExitCode))
			return
		}
		c.setStatus("warn", fmt.Sprintf("Paused @ line %d (RIP 0x%x)", snap.Line, snap.RIP))
	}()
}

// StopDebug terminates any active debugger process and resets debug state.
func (c *Controller) StopDebug() {
	c.mu.Lock()
	was := c.debugging
	c.debugging = false
	c.debugSnap = debug.Snapshot{}
	dbg := c.dbg
	c.mu.Unlock()

	if dbg != nil {
		dbg.Stop()
	}
	if was {
		c.setStatus("idle", "Debug stopped")
		c.AppendLog("[debug] session stopped")
	}
}

// Close releases background processes on shutdown.
func (c *Controller) Close() {
	c.StopDebug()
}

func (c *Controller) setStatus(kind, msg string) {
	c.mu.Lock()
	c.statusKind = kind
	c.statusText = msg
	c.mu.Unlock()
	c.invalidate()
}

func (c *Controller) clearBusy() {
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
	c.invalidate()
}

func (c *Controller) appendMultiline(prefix, text string) {
	trimmed := strings.TrimRight(text, "\n")
	if trimmed == "" {
		return
	}
	var lines []string
	for ln := range strings.SplitSeq(trimmed, "\n") {
		lines = append(lines, prefix+ln)
	}
	c.AppendLog(lines...)
}
```

- [ ] **Step 4: Run tests with `-race`**

Run: `go test -race -tags novulkan -v ./internal/app/...`
Expected: PASS.

---

### Task 7: Gio Theme Resolver & System Font Registry (`internal/ui/theme/`)

**Files:**
- Create: `internal/ui/theme/fonts.go`
- Create: `internal/ui/theme/resolver.go`
- Create: `internal/ui/theme/resolver_test.go`

- [ ] **Step 1: Write the failing unit tests in `internal/ui/theme/resolver_test.go`**

```go
package theme_test

import (
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/unit"
)

func TestResolveThemePerSectionFontsAndScale(t *testing.T) {
	reg := uitheme.NewFontRegistry()
	cfg := config.DefaultConfig()
	cfg.Accessibility.UIScale = 1.5
	cfg.SetFont(config.SectionRegisters, config.FontConfig{
		Family:     "Go Mono",
		Size:       12,
		LineHeight: 1.4,
	})
	cfg.SetFont(config.SectionEditor, config.FontConfig{
		Family:     "NonExistentFontXYZ",
		Size:       14,
		LineHeight: 1.5,
	})

	rt := uitheme.Resolve(cfg, t.TempDir(), reg)
	regStyle := rt.Section(config.SectionRegisters)
	if regStyle.Size != unit.Sp(18) {
		t.Fatalf("expected scaled registers font size 18sp, got %v", regStyle.Size)
	}

	// Missing font must fall back gracefully to Go Mono with a warning.
	edStyle := rt.Section(config.SectionEditor)
	if edStyle.Font.Typeface != "Go Mono" {
		t.Fatalf("expected fallback typeface Go Mono, got %q", edStyle.Font.Typeface)
	}
	if len(rt.Warnings) == 0 {
		t.Fatalf("expected warning for missing font family")
	}

	cs := rt.EditorColorScheme()
	if cs.Name != "Tokyo Night" {
		t.Fatalf("expected Tokyo Night color scheme, got %q", cs.Name)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test -tags novulkan ./internal/ui/theme/...`
Expected: FAIL — `NewFontRegistry` / `Resolve` undefined.

- [ ] **Step 3: Implement `internal/ui/theme/fonts.go` and `internal/ui/theme/resolver.go`**

`internal/ui/theme/fonts.go`:
```go
// Package theme resolves headless config palettes and per-section typography into Gio styles,
// managing bundled Go fonts alongside lazily loaded Linux system fonts.
package theme

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
)

// FontRegistry manages built-in Go fonts and discovered system TTF/OTF font families.
type FontRegistry struct {
	mu           sync.Mutex
	families     []string
	familyFiles  map[string][]string
	loadedFaces  map[string][]font.FontFace
	shaper       *text.Shaper
	loadedKeys   string
	discovered   bool
}

// NewFontRegistry creates a registry preloaded with bundled Go and Go Mono fonts.
func NewFontRegistry() *FontRegistry {
	base := gofont.Collection()
	return &FontRegistry{
		families:    []string{"Go", "Go Mono"},
		familyFiles: make(map[string][]string),
		loadedFaces: make(map[string][]font.FontFace),
		shaper:      text.NewShaper(text.WithCollection(base)),
	}
}

// DiscoverAsync scans installed system fonts via `fc-list` off the UI thread and calls onDone.
func (r *FontRegistry) DiscoverAsync(onDone func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()

		discovered := scanFontconfig(ctx)

		r.mu.Lock()
		r.familyFiles = discovered
		all := []string{"Go", "Go Mono"}
		for fam := range discovered {
			if fam != "Go" && fam != "Go Mono" {
				all = append(all, fam)
			}
		}
		slices.Sort(all[2:])
		r.families = all
		r.discovered = true
		r.mu.Unlock()

		if onDone != nil {
			onDone()
		}
	}()
}

// Families returns all known font families (bundled Go/Go Mono first, then sorted system fonts).
func (r *FontRegistry) Families() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.families)
}

// EnsureFamilies loads any requested system font families lazily and returns a text.Shaper
// plus a map of family -> actual typeface resolved (falling back to defaultFallback on error).
func (r *FontRegistry) EnsureFamilies(requested []string) (*text.Shaper, map[string]bool, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	available := map[string]bool{"Go": true, "Go Mono": true}
	var warnings []string
	var activeExternal []string

	for _, fam := range requested {
		if fam == "" || fam == "Go" || fam == "Go Mono" {
			continue
		}
		if _, cached := r.loadedFaces[fam]; cached {
			available[fam] = true
			activeExternal = append(activeExternal, fam)
			continue
		}
		paths := r.familyFiles[fam]
		if len(paths) == 0 {
			warnings = append(warnings, fmt.Sprintf("font %q not found; using fallback", fam))
			continue
		}
		var faces []font.FontFace
		for _, p := range paths {
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			parsed, err := opentype.ParseCollection(raw)
			if err != nil {
				continue
			}
			for i := range parsed {
				parsed[i].Font.Typeface = font.Typeface(fam)
			}
			faces = append(faces, parsed...)
		}
		if len(faces) == 0 {
			warnings = append(warnings, fmt.Sprintf("font %q could not be parsed; using fallback", fam))
			continue
		}
		r.loadedFaces[fam] = faces
		available[fam] = true
		activeExternal = append(activeExternal, fam)
	}

	slices.Sort(activeExternal)
	activeExternal = slices.Compact(activeExternal)
	key := strings.Join(activeExternal, "\x00")
	if key != r.loadedKeys {
		collection := append([]font.FontFace(nil), gofont.Collection()...)
		for _, fam := range activeExternal {
			collection = append(collection, r.loadedFaces[fam]...)
		}
		r.shaper = text.NewShaper(text.WithCollection(collection))
		r.loadedKeys = key
	}

	return r.shaper, available, warnings
}

func scanFontconfig(ctx context.Context) map[string][]string {
	out := make(map[string][]string)
	cmd := exec.CommandContext(ctx, "fc-list", "--format=%{family}\t%{file}\n")
	raw, err := cmd.Output()
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		famPart, filePath, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			continue
		}
		filePath = strings.TrimSpace(filePath)
		lower := strings.ToLower(filePath)
		if !strings.HasPrefix(filePath, "/") ||
			(!strings.HasSuffix(lower, ".ttf") && !strings.HasSuffix(lower, ".otf") && !strings.HasSuffix(lower, ".ttc")) {
			continue
		}
		for fam := range strings.SplitSeq(famPart, ",") {
			fam = strings.TrimSpace(fam)
			if fam == "" {
				continue
			}
			if !slices.Contains(out[fam], filePath) && len(out[fam]) < 4 {
				out[fam] = append(out[fam], filePath)
			}
		}
	}
	return out
}
```

`internal/ui/theme/resolver.go`:
```go
package theme

import (
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/lang"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	gvcolor "github.com/oligo/gvcode/color"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
)

// Token scope names wired between lang.TokenKind and gvcode's syntax ColorScheme.
const (
	ScopeMnemonic  gvsyntax.StyleScope = "asm.mnemonic"
	ScopeRegister  gvsyntax.StyleScope = "asm.register"
	ScopeDirective gvsyntax.StyleScope = "asm.directive"
	ScopeLabel     gvsyntax.StyleScope = "asm.label"
	ScopeNumber    gvsyntax.StyleScope = "asm.number"
	ScopeString    gvsyntax.StyleScope = "asm.string"
	ScopeComment   gvsyntax.StyleScope = "asm.comment"
)

// SectionTextStyle holds resolved Gio typography for one IDE section.
type SectionTextStyle struct {
	Font       font.Font
	Size       unit.Sp
	LineHeight unit.Sp
	Scale      float32
}

// ResolvedTheme is the live Gio visual state derived from config.Config.
type ResolvedTheme struct {
	Palette        config.Palette
	Shaper         *text.Shaper
	Material       *material.Theme
	UIScale        float32
	FocusRingWidth unit.Dp
	sections       map[config.FontSection]SectionTextStyle
	Warnings       []string
}

// Resolve converts cfg into a ResolvedTheme ready for immediate rendering.
func Resolve(cfg config.Config, themesDir string, reg *FontRegistry) *ResolvedTheme {
	cfg = config.Normalize(cfg)
	pal, warnings := config.ResolvePalette(cfg, themesDir)

	var requested []string
	for _, sec := range config.AllFontSections() {
		requested = append(requested, cfg.FontFor(sec).Family)
	}
	shaper, avail, fontWarn := reg.EnsureFamilies(requested)
	warnings = append(warnings, fontWarn...)

	sections := make(map[config.FontSection]SectionTextStyle, 7)
	for _, sec := range config.AllFontSections() {
		fc := cfg.FontFor(sec)
		fam := fc.Family
		if !avail[fam] {
			if sec.IsMonospaceDefault() {
				fam = "Go Mono"
			} else {
				fam = "Go"
			}
		}
		effSize := cfg.EffectiveFontSize(sec)
		sections[sec] = SectionTextStyle{
			Font:       font.Font{Typeface: font.Typeface(fam)},
			Size:       unit.Sp(effSize),
			LineHeight: unit.Sp(effSize * fc.LineHeight),
			Scale:      fc.LineHeight,
		}
	}

	mat := material.NewTheme()
	mat.Shaper = shaper
	mat.Palette = material.Palette{
		Bg:         pal.PanelBg,
		Fg:         pal.Text,
		ContrastBg: pal.Accent,
		ContrastFg: pal.Bg,
	}

	return &ResolvedTheme{
		Palette:        pal,
		Shaper:         shaper,
		Material:       mat,
		UIScale:        cfg.Accessibility.UIScale,
		FocusRingWidth: unit.Dp(cfg.Accessibility.FocusRingWidthDp),
		sections:       sections,
		Warnings:       warnings,
	}
}

// Section returns the resolved font style for one of the 7 IDE sections.
func (r *ResolvedTheme) Section(sec config.FontSection) SectionTextStyle {
	if s, ok := r.sections[sec]; ok {
		return s
	}
	return r.sections[config.SectionEditor]
}

// Label constructs a material.LabelStyle pre-configured for sec with optional font weight.
func (r *ResolvedTheme) Label(sec config.FontSection, weight font.Weight, txt string) material.LabelStyle {
	st := r.Section(sec)
	l := material.Body2(r.Material, txt)
	l.Font = st.Font
	l.Font.Weight = weight
	l.TextSize = st.Size
	l.LineHeight = st.LineHeight
	l.Color = r.Palette.Text
	return l
}

// EditorColorScheme builds the gvcode syntax ColorScheme from the resolved palette.
func (r *ResolvedTheme) EditorColorScheme() gvsyntax.ColorScheme {
	p := r.Palette
	cs := gvsyntax.ColorScheme{
		Name:            p.Name,
		Foreground:      gvcolor.MakeColor(p.Text),
		Background:      gvcolor.MakeColor(p.EditorBg),
		SelectColor:     gvcolor.MakeColor(p.SelectionBg),
		LineColor:       gvcolor.MakeColor(p.ActiveLineBg),
		LineNumberColor: gvcolor.MakeColor(p.LineNum),
	}

	transparent := gvcolor.Color{}
	cs.AddStyle(ScopeMnemonic, gvsyntax.Bold, gvcolor.MakeColor(p.Mnemonic), transparent)
	cs.AddStyle(ScopeRegister, 0, gvcolor.MakeColor(p.Register), transparent)
	cs.AddStyle(ScopeDirective, 0, gvcolor.MakeColor(p.Directive), transparent)
	cs.AddStyle(ScopeLabel, gvsyntax.Bold, gvcolor.MakeColor(p.Label), transparent)
	cs.AddStyle(ScopeNumber, 0, gvcolor.MakeColor(p.Number), transparent)
	cs.AddStyle(ScopeString, 0, gvcolor.MakeColor(p.String), transparent)
	cs.AddStyle(ScopeComment, gvsyntax.Italic, gvcolor.MakeColor(p.Comment), transparent)
	return cs
}

// ScopeForToken maps a headless lang.TokenKind to a gvcode syntax.StyleScope.
func ScopeForToken(k lang.TokenKind) gvsyntax.StyleScope {
	switch k {
	case lang.TokenMnemonic:
		return ScopeMnemonic
	case lang.TokenRegister:
		return ScopeRegister
	case lang.TokenDirective:
		return ScopeDirective
	case lang.TokenLabel:
		return ScopeLabel
	case lang.TokenNumber:
		return ScopeNumber
	case lang.TokenString:
		return ScopeString
	case lang.TokenComment:
		return ScopeComment
	default:
		return ""
	}
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -tags novulkan -v ./internal/ui/theme/...`
Expected: PASS.

---

### Task 8: Reusable Bespoke Gio Components (`internal/ui/components/primitives.go`)

**Files:**
- Create: `internal/ui/components/primitives.go`

- [ ] **Step 1: Implement `internal/ui/components/primitives.go`**

Provides flat IDE buttons with accessible focus rings (`FocusRingWidth`), status/RFLAGS pills, 1dp dividers, panel headers, and modal overlay containers — all reading colors and typography strictly from `*uitheme.ResolvedTheme`.

```go
// Package components provides reusable, accessible Gio widgets styled exclusively
// from ResolvedTheme (flat buttons with focus rings, pills, dividers, headers, modals).
package components

import (
	"image"
	"image/color"

	"github.com/arthurdm10/ayra-ide/internal/config"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// FillRect paints a solid rectangle filling gtx.Constraints.Max.
func FillRect(gtx layout.Context, c color.NRGBA) {
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// HDivider draws a 1dp horizontal hairline divider.
func HDivider(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(gtx.Dp(unit.Dp(1)), 1)
	sz := image.Pt(gtx.Constraints.Max.X, h)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

// VDivider draws a 1dp vertical hairline divider.
func VDivider(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	w := max(gtx.Dp(unit.Dp(1)), 1)
	sz := image.Pt(w, gtx.Constraints.Max.Y)
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return layout.Dimensions{Size: sz}
}

// CompactButton renders a flat IDE button with hover highlight and accessible focus ring.
func CompactButton(
	gtx layout.Context,
	th *uitheme.ResolvedTheme,
	sec config.FontSection,
	btn *widget.Clickable,
	label string,
	accent color.NRGBA,
	filled bool,
) layout.Dimensions {
	p := th.Palette
	bg := p.HeaderBg
	fg := accent
	border := p.Border
	if filled {
		bg = accent
		fg = p.Bg
		border = accent
	}
	if btn.Hovered() {
		bg = lighten(bg, 14)
		if !filled {
			border = accent
		}
	}
	strokeWidth := float32(gtx.Dp(unit.Dp(1)))
	if gtx.Focused(btn) {
		border = p.FocusRing
		strokeWidth = float32(gtx.Dp(th.FocusRingWidth))
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				r := gtx.Dp(unit.Dp(5))
				rr := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, r)
				paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
				stroke := clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeWidth}.Op()
				paint.FillShape(gtx.Ops, border, stroke)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := th.Label(sec, font.SemiBold, label)
					l.Color = fg
					return l.Layout(gtx)
				})
			},
		)
	})
}

// Pill renders a compact badge for RFLAGS and status tags using the given section font.
func Pill(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, txt string, bg, fg color.NRGBA) layout.Dimensions {
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			r := gtx.Dp(unit.Dp(4))
			rr := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, r)
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := th.Label(sec, font.Bold, txt)
				l.Color = fg
				return l.Layout(gtx)
			})
		},
	)
}

// PanelHeader renders a consistent panel header bar styled with the section's own font.
func PanelHeader(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, title, subtitle string) layout.Dimensions {
	p := th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)}.Push(gtx.Ops).Pop()
			paint.ColorOp{Color: p.HeaderBg}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(sec, font.Bold, title)
						l.Color = p.Text
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := th.Label(sec, font.Normal, subtitle)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}

// TextField renders a compact bordered single-line text input styled with ResolvedTheme.
func TextField(gtx layout.Context, th *uitheme.ResolvedTheme, sec config.FontSection, ed *widget.Editor, hint string) layout.Dimensions {
	p := th.Palette
	st := th.Section(sec)
	border := p.Border
	strokeW := float32(gtx.Dp(unit.Dp(1)))
	if gtx.Focused(ed) {
		border = p.FocusRing
		strokeW = float32(gtx.Dp(th.FocusRingWidth))
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			r := gtx.Dp(unit.Dp(4))
			rr := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, r)
			paint.FillShape(gtx.Ops, p.EditorBg, rr.Op(gtx.Ops))
			stroke := clip.Stroke{Path: rr.Path(gtx.Ops), Width: strokeW}.Op()
			paint.FillShape(gtx.Ops, border, stroke)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				m := material.Editor(th.Material, ed, hint)
				m.Font = st.Font
				m.TextSize = st.Size
				m.Color = p.Text
				m.HintColor = p.TextMuted
				m.SelectionColor = p.SelectionBg
				return m.Layout(gtx)
			})
		},
	)
}

func lighten(c color.NRGBA, delta uint8) color.NRGBA {
	add := func(v, d uint8) uint8 {
		if int(v)+int(d) > 255 {
			return 255
		}
		return v + d
	}
	return color.NRGBA{R: add(c.R, delta), G: add(c.G, delta), B: add(c.B, delta), A: c.A}
}
```

- [ ] **Step 2: Verify package compiles**

Run: `go build -tags novulkan ./internal/ui/components/...`
Expected: Exit code 0.

---

### Task 9: Modular Panels, Live Settings Modal & `cmd/ayra-ide/main.go`

**Files:**
- Create: `internal/ui/panels/gutter.go`
- Create: `internal/ui/panels/settings.go`
- Create: `internal/ui/panels/shell.go`
- Create: `internal/ui/panels/shell_test.go`
- Create: `cmd/ayra-ide/main.go`
- Modify: `Makefile` (`PKG := ./cmd/ayra-ide`)
- Delete old PoC files: `main.go`, `internal/syntax/x86.go`, `internal/theme/theme.go`, `internal/debugger/gdb.go`, `internal/toolchain/builder.go`, `internal/toolchain/builder_test.go`, `internal/ui/app.go`, `internal/ui/gutter.go`

- [ ] **Step 1: Create `internal/ui/panels/gutter.go`**

Interactive breakpoint + active `RIP` gutter backed by `app.Controller` and live `*uitheme.ResolvedTheme`.

```go
// Package panels composes the Ayra IDE desktop workspace panels on top of Gio and gvcode.
// Every panel reads colors and per-section typography exclusively from ResolvedTheme.
package panels

import (
	"fmt"
	"image"

	"github.com/arthurdm10/ayra-ide/internal/app"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/gutter"
)

// BreakpointGutter renders clickable breakpoint markers and highlights the active RIP line.
type BreakpointGutter struct {
	ctrl       *app.Controller
	th         *uitheme.ResolvedTheme
	activeLine int
}

func NewBreakpointGutter(ctrl *app.Controller, th *uitheme.ResolvedTheme) *BreakpointGutter {
	return &BreakpointGutter{ctrl: ctrl, th: th}
}

func (g *BreakpointGutter) SetTheme(th *uitheme.ResolvedTheme) { g.th = th }
func (g *BreakpointGutter) SetActiveLine(line1 int)            { g.activeLine = line1 }

func (g *BreakpointGutter) ID() string    { return "asm-breakpoints" }
func (g *BreakpointGutter) Priority() int { return 200 }
func (g *BreakpointGutter) Width(layout.Context, *text.Shaper, text.Parameters, int) unit.Dp {
	return unit.Dp(18)
}

func (g *BreakpointGutter) HandleClick(line int, _ pointer.Source, _ int, _ key.Modifiers) bool {
	if line < 0 {
		return false
	}
	g.ctrl.ToggleBreakpoint(line)
	return true
}

func (g *BreakpointGutter) HandleHover(line int) *gutter.HoverInfo {
	if g.activeLine > 0 && line == g.activeLine-1 {
		return &gutter.HoverInfo{Text: fmt.Sprintf("Active RIP (line %d)", line+1)}
	}
	if g.ctrl.HasBreakpoint(line) {
		return &gutter.HoverInfo{Text: fmt.Sprintf("Breakpoint on line %d (click to remove)", line+1)}
	}
	return nil
}

func (g *BreakpointGutter) HighlightedLines() []gutter.LineHighlight {
	if g.activeLine <= 0 {
		return nil
	}
	return []gutter.LineHighlight{{
		Line:  g.activeLine - 1,
		Color: gvcolor.MakeColor(g.th.Palette.ActiveRIPBg),
	}}
}

func (g *BreakpointGutter) Layout(gtx layout.Context, ctx gutter.GutterContext) layout.Dimensions {
	w, h := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	cx := float32(w) * 0.5

	for _, para := range ctx.Paragraphs {
		ascent := float32(para.Ascent.Round())
		descent := float32(para.Descent.Round())
		cy := float32(para.StartY-ctx.Viewport.Min.Y) - (ascent-descent)*0.45

		if g.ctrl.HasBreakpoint(para.Index) {
			r := float32(gtx.Dp(unit.Dp(4.5)))
			rect := image.Rect(int(cx-r), int(cy-r), int(cx+r), int(cy+r))
			paint.FillShape(gtx.Ops, g.th.Palette.BreakpointDot, clip.Ellipse(rect).Op(gtx.Ops))
		}
		if g.activeLine > 0 && para.Index == g.activeLine-1 {
			s := float32(gtx.Dp(unit.Dp(5)))
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-s*0.7, cy-s))
			p.LineTo(f32.Pt(cx+s, cy))
			p.LineTo(f32.Pt(cx-s*0.7, cy+s))
			p.Close()
			paint.FillShape(gtx.Ops, g.th.Palette.Warning, clip.Outline{Path: p.End()}.Op())
		}
	}
	return layout.Dimensions{Size: image.Pt(w, h)}
}
```

- [ ] **Step 2: Create `internal/ui/panels/settings.go`**

Live Settings modal allowing instant updates to:
- Theme preset (built-in + custom JSON themes from `themesDir`)
- Accessibility: High Contrast toggle, UI Scale `-`/`+` (`0.75`..`2.50`), Focus Ring width `-`/`+` (`1`..`4` dp)
- **Per-Section Typography:** Cycle font family (from bundled + discovered system fonts) and adjust font size `-`/`+` independently for all 7 sections (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`)
- Reset Overrides / Reset All Defaults

```go
package panels

import (
	"fmt"
	"image"
	"image/color"
	"slices"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

type sectionFontControls struct {
	prevFamily widget.Clickable
	nextFamily widget.Clickable
	decSize    widget.Clickable
	incSize    widget.Clickable
}

// SettingsModal renders the live appearance, accessibility, color override, and per-section font editor.
type SettingsModal struct {
	open bool

	list           widget.List
	btnClose       widget.Clickable
	btnPrevTheme   widget.Clickable
	btnNextTheme   widget.Clickable
	btnHighContr   widget.Clickable
	btnScaleDec    widget.Clickable
	btnScaleInc    widget.Clickable
	btnFocusDec    widget.Clickable
	btnFocusInc    widget.Clickable
	btnResetAll    widget.Clickable
	btnPrevToken   widget.Clickable
	btnNextToken   widget.Clickable
	btnApplyColor  widget.Clickable
	btnClearColor  widget.Clickable
	tokenIdx       int
	hexInput       widget.Editor
	hexError       string
	sectionCtrls   map[config.FontSection]*sectionFontControls
}

func NewSettingsModal() *SettingsModal {
	ctrls := make(map[config.FontSection]*sectionFontControls, 7)
	for _, sec := range config.AllFontSections() {
		ctrls[sec] = &sectionFontControls{}
	}
	m := &SettingsModal{sectionCtrls: ctrls}
	m.list.Axis = layout.Vertical
	m.hexInput.SingleLine = true
	m.hexInput.Submit = true
	return m
}

func (m *SettingsModal) Open() bool    { return m.open }
func (m *SettingsModal) Toggle()       { m.open = !m.open }
func (m *SettingsModal) SetOpen(v bool) { m.open = v }

func (m *SettingsModal) Layout(
	gtx layout.Context,
	ctrl *app.Controller,
	th *uitheme.ResolvedTheme,
	fonts *uitheme.FontRegistry,
	snap app.StateSnapshot,
) layout.Dimensions {
	if !m.open {
		return layout.Dimensions{}
	}

	m.handleInput(gtx, ctrl, fonts, snap)

	p := th.Palette
	// Scrim backdrop
	components.FillRect(gtx, color.NRGBA{R: 0, G: 0, B: 0, A: 0x99})

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		maxW := min(gtx.Dp(unit.Dp(720)), gtx.Constraints.Max.X-gtx.Dp(unit.Dp(32)))
		maxH := min(gtx.Dp(unit.Dp(620)), gtx.Constraints.Max.Y-gtx.Dp(unit.Dp(32)))
		gtx.Constraints = layout.Exact(image.Pt(max(maxW, 320), max(maxH, 280)))

		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				r := gtx.Dp(unit.Dp(8))
				rr := clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Max}, r)
				paint.FillShape(gtx.Ops, p.PanelBg, rr.Op(gtx.Ops))
				stroke := clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(unit.Dp(1)))}.Op()
				paint.FillShape(gtx.Ops, p.Border, stroke)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(10), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := th.Label(config.SectionMenu, font.Bold, "Settings — Appearance, Accessibility & Per-Section Fonts")
									return l.Layout(gtx)
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &m.btnResetAll, "Reset Defaults", p.Warning, false)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &m.btnClose, "Close", p.Accent, true)
								}),
							)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.layoutBody(gtx, th, snap)
					}),
				)
			},
		)
	})
}

func (m *SettingsModal) handleInput(gtx layout.Context, ctrl *app.Controller, fonts *uitheme.FontRegistry, snap app.StateSnapshot) {
	if m.btnClose.Clicked(gtx) {
		m.open = false
		return
	}
	if m.btnResetAll.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { *c = config.DefaultConfig() })
		return
	}

	themes := config.ListThemes(ctrl.ThemesDir())
	if m.btnPrevTheme.Clicked(gtx) && len(themes) > 0 {
		idx := max(slices.Index(themes, snap.Config.Theme), 0)
		next := themes[(idx-1+len(themes))%len(themes)]
		ctrl.UpdateConfig(func(c *config.Config) { c.Theme = next })
	}
	if m.btnNextTheme.Clicked(gtx) && len(themes) > 0 {
		idx := max(slices.Index(themes, snap.Config.Theme), 0)
		next := themes[(idx+1)%len(themes)]
		ctrl.UpdateConfig(func(c *config.Config) { c.Theme = next })
	}
	if m.btnHighContr.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.HighContrast = !c.Accessibility.HighContrast })
	}
	if m.btnScaleDec.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale -= 0.1 })
	}
	if m.btnScaleInc.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.UIScale += 0.1 })
	}
	if m.btnFocusDec.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.FocusRingWidthDp -= 1 })
	}
	if m.btnFocusInc.Clicked(gtx) {
		ctrl.UpdateConfig(func(c *config.Config) { c.Accessibility.FocusRingWidthDp += 1 })
	}

	keys := config.PaletteKeys()
	if m.btnPrevToken.Clicked(gtx) && len(keys) > 0 {
		m.tokenIdx = (m.tokenIdx - 1 + len(keys)) % len(keys)
		m.hexError = ""
		m.hexInput.SetText("")
	}
	if m.btnNextToken.Clicked(gtx) && len(keys) > 0 {
		m.tokenIdx = (m.tokenIdx + 1) % len(keys)
		m.hexError = ""
		m.hexInput.SetText("")
	}
	if m.btnApplyColor.Clicked(gtx) && len(keys) > 0 {
		key := keys[m.tokenIdx]
		rawHex := m.hexInput.Text()
		if _, err := config.ParseHexColor(rawHex); err != nil {
			m.hexError = err.Error()
		} else {
			m.hexError = ""
			ctrl.UpdateConfig(func(c *config.Config) { c.ThemeOverrides[key] = rawHex })
		}
	}
	if m.btnClearColor.Clicked(gtx) && len(keys) > 0 {
		key := keys[m.tokenIdx]
		m.hexError = ""
		m.hexInput.SetText("")
		ctrl.UpdateConfig(func(c *config.Config) { delete(c.ThemeOverrides, key) })
	}

	families := fonts.Families()
	for _, sec := range config.AllFontSections() {
		sc := m.sectionCtrls[sec]
		fc := snap.Config.FontFor(sec)
		if sc.prevFamily.Clicked(gtx) && len(families) > 0 {
			idx := max(slices.Index(families, fc.Family), 0)
			fc.Family = families[(idx-1+len(families))%len(families)]
			ctrl.UpdateConfig(func(c *config.Config) { c.SetFont(sec, fc) })
		}
		if sc.nextFamily.Clicked(gtx) && len(families) > 0 {
			idx := max(slices.Index(families, fc.Family), 0)
			fc.Family = families[(idx+1)%len(families)]
			ctrl.UpdateConfig(func(c *config.Config) { c.SetFont(sec, fc) })
		}
		if sc.decSize.Clicked(gtx) {
			fc.Size -= 0.5
			ctrl.UpdateConfig(func(c *config.Config) { c.SetFont(sec, fc) })
		}
		if sc.incSize.Clicked(gtx) {
			fc.Size += 0.5
			ctrl.UpdateConfig(func(c *config.Config) { c.SetFont(sec, fc) })
		}
	}
}

func (m *SettingsModal) layoutBody(gtx layout.Context, th *uitheme.ResolvedTheme, snap app.StateSnapshot) layout.Dimensions {
	p := th.Palette
	sections := config.AllFontSections()

	// Rows: 0 = Theme & Accessibility header, 1 = Theme, 2 = High Contrast, 3 = UI Scale, 4 = Focus Ring,
	// 5 = Color Token Override, 6 = Fonts header, 7..13 = 7 FontSections, 14 = Warnings (if any)
	totalRows := 7 + len(sections)
	if len(th.Warnings) > 0 || m.hexError != "" {
		totalRows++
	}

	return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(12), Left: unit.Dp(16), Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return m.list.Layout(gtx, totalRows, func(gtx layout.Context, i int) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				switch i {
				case 0:
					l := th.Label(config.SectionMenu, font.Bold, "THEME & ACCESSIBILITY")
					l.Color = p.Accent
					return l.Layout(gtx)
				case 1:
					return settingRow(gtx, th, "Active Theme", func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnPrevTheme, "◀", p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, th, config.SectionMenu, th.Palette.Name, p.HeaderBg, p.Accent)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnNextTheme, "▶", p.Text, false)
							}),
						)
					})
				case 2:
					state := "OFF"
					accent := p.TextMuted
					if snap.Config.Accessibility.HighContrast {
						state = "ON"
						accent = p.Success
					}
					return settingRow(gtx, th, "High Contrast Mode", func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, th, config.SectionMenu, &m.btnHighContr, state, accent, snap.Config.Accessibility.HighContrast)
					})
				case 3:
					return settingRow(gtx, th, "Global UI Scale", func(gtx layout.Context) layout.Dimensions {
						return stepperRow(gtx, th, &m.btnScaleDec, &m.btnScaleInc, fmt.Sprintf("%.0f%%", snap.Config.Accessibility.UIScale*100))
					})
				case 4:
					return settingRow(gtx, th, "Focus Ring Width", func(gtx layout.Context) layout.Dimensions {
						return stepperRow(gtx, th, &m.btnFocusDec, &m.btnFocusInc, fmt.Sprintf("%.0f dp", snap.Config.Accessibility.FocusRingWidthDp))
					})
				case 5:
					keys := config.PaletteKeys()
					tokKey := keys[m.tokenIdx]
					curHex := th.Palette.TokenHex(tokKey)
					if m.hexInput.Text() == "" {
						m.hexInput.SetText(curHex)
					}
					return settingRow(gtx, th, "Color Override", func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnPrevToken, "◀", p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Pill(gtx, th, config.SectionMenu, tokKey, p.HeaderBg, p.Accent)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnNextToken, "▶", p.Text, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min.X = gtx.Dp(unit.Dp(96))
								gtx.Constraints.Max.X = gtx.Dp(unit.Dp(110))
								return components.TextField(gtx, th, config.SectionConsole, &m.hexInput, curHex)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnApplyColor, "Apply", p.Success, true)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, th, config.SectionMenu, &m.btnClearColor, "Reset", p.TextMuted, false)
							}),
						)
					})
				case 6:
					l := th.Label(config.SectionMenu, font.Bold, "PER-SECTION TYPOGRAPHY (FAMILY & SIZE)")
					l.Color = p.Accent
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, l.Layout)
				default:
					secIdx := i - 7
					if secIdx < len(sections) {
						sec := sections[secIdx]
						fc := snap.Config.FontFor(sec)
						sc := m.sectionCtrls[sec]
						return settingRow(gtx, th, sec.Label(), func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &sc.prevFamily, "◀", p.Text, false)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.Pill(gtx, th, sec, fc.Family, p.HeaderBg, p.Text)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return components.CompactButton(gtx, th, config.SectionMenu, &sc.nextFamily, "▶", p.Text, false)
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return stepperRow(gtx, th, &sc.decSize, &sc.incSize, fmt.Sprintf("%.1f sp", fc.Size))
								}),
							)
						})
					}
					msg := m.hexError
					if msg == "" && len(th.Warnings) > 0 {
						msg = th.Warnings[0]
					}
					l := th.Label(config.SectionConsole, font.Normal, "Notice: "+msg)
					l.Color = p.Warning
					return l.Layout(gtx)
				}
			})
		})
	})
}

func settingRow(gtx layout.Context, th *uitheme.ResolvedTheme, title string, control layout.Widget) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Dp(unit.Dp(180))
			return th.Label(config.SectionMenu, font.Normal, title).Layout(gtx)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
		layout.Rigid(control),
	)
}

func stepperRow(gtx layout.Context, th *uitheme.ResolvedTheme, dec, inc *widget.Clickable, value string) layout.Dimensions {
	p := th.Palette
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, dec, "−", p.Text, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.Pill(gtx, th, config.SectionMenu, value, p.HeaderBg, p.Text)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.CompactButton(gtx, th, config.SectionMenu, inc, "+", p.Text, false)
		}),
	)
}
```

- [ ] **Step 3: Create `internal/ui/panels/shell.go` and `internal/ui/panels/shell_test.go`**

`internal/ui/panels/shell.go` wires Toolbar (`SectionMenu`), Editor (`SectionEditor`), Registers & RFLAGS (`SectionRegisters`), Stack (`SectionStack`), Console (`SectionConsole`), Status Bar (`SectionMenu`), and `SettingsModal` — re-resolving `*uitheme.ResolvedTheme` automatically whenever `snap.ConfigVersion` changes!

```go
package panels

import (
	"fmt"
	"strings"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/lang"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/components"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter/providers"
	gvsyntax "github.com/oligo/gvcode/textstyle/syntax"
	gvwidget "github.com/oligo/gvcode/widget"
)

// Shell is the root Gio view for Ayra IDE.
type Shell struct {
	ctrl       *app.Controller
	fonts      *uitheme.FontRegistry
	th         *uitheme.ResolvedTheme
	cfgVersion uint64

	editor   *gvcode.Editor
	bpGutter *BreakpointGutter
	settings *SettingsModal

	btnRun       widget.Clickable
	btnDebug     widget.Clickable
	btnStep      widget.Clickable
	btnNext      widget.Clickable
	btnContinue  widget.Clickable
	btnStop      widget.Clickable
	btnAsm       widget.Clickable
	btnFormat    widget.Clickable
	btnSettings  widget.Clickable
	btnClearLogs widget.Clickable

	regList     widget.List
	stackList   widget.List
	consoleList widget.List
}

// NewShell initializes the root IDE shell and resolves the initial theme & fonts.
func NewShell(ctrl *app.Controller, fonts *uitheme.FontRegistry) *Shell {
	snap := ctrl.Snapshot()
	th := uitheme.Resolve(snap.Config, ctrl.ThemesDir(), fonts)

	bpGutter := NewBreakpointGutter(ctrl, th)
	ed := gvwidget.NewEditor(th.Material)
	ed.WithOptions(
		gvcode.WithGutter(providers.NewLineNumberProviderWithMinDigits(3)),
		gvcode.WithGutter(bpGutter),
		gvcode.WithGutterGap(unit.Dp(8)),
	)

	s := &Shell{
		ctrl:       ctrl,
		fonts:      fonts,
		th:         th,
		cfgVersion: snap.ConfigVersion,
		editor:     ed,
		bpGutter:   bpGutter,
		settings:   NewSettingsModal(),
	}
	s.regList.Axis = layout.Vertical
	s.stackList.Axis = layout.Vertical
	s.consoleList.Axis = layout.Vertical

	s.applyEditorTheme(snap.Config)
	s.editor.SetText(toolchain.DefaultSource(snap.Assembler))
	s.rehighlight()
	return s
}

func (s *Shell) applyEditorTheme(cfg config.Config) {
	edStyle := s.th.Section(config.SectionEditor)
	s.bpGutter.SetTheme(s.th)
	s.editor.WithOptions(
		gvcode.WithFont(edStyle.Font),
		gvcode.WithTextSize(edStyle.Size),
		gvcode.WithLineHeight(edStyle.LineHeight, 1.0),
		gvcode.WithTabWidth(cfg.Editor.TabWidth),
		gvcode.WithSoftTab(cfg.Editor.SoftTabs),
		gvcode.WithColorScheme(s.th.EditorColorScheme()),
	)
}

func (s *Shell) rehighlight() {
	raw := lang.TokenizeX86(s.editor.Text())
	tokens := make([]gvsyntax.Token, 0, len(raw))
	for _, tok := range raw {
		if scope := uitheme.ScopeForToken(tok.Kind); scope != "" {
			tokens = append(tokens, gvsyntax.Token{Start: tok.Start, End: tok.End, Scope: scope})
		}
	}
	s.editor.SetSyntaxTokens(tokens...)
}

// Layout draws the full IDE workspace and optional Settings modal.
func (s *Shell) Layout(gtx layout.Context) layout.Dimensions {
	snap := s.ctrl.Snapshot()
	if snap.ConfigVersion != s.cfgVersion {
		s.th = uitheme.Resolve(snap.Config, s.ctrl.ThemesDir(), s.fonts)
		s.cfgVersion = snap.ConfigVersion
		s.applyEditorTheme(snap.Config)
		s.rehighlight()
	}
	s.bpGutter.SetActiveLine(snap.ActiveLine)

	s.handleClicks(gtx, snap)
	for {
		evt, ok := s.editor.Update(gtx)
		if !ok {
			break
		}
		if _, changed := evt.(gvcode.ChangeEvent); changed {
			s.rehighlight()
		}
	}

	p := s.th.Palette
	components.FillRect(gtx, p.Bg)

	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutToolbar(gtx, snap) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Flexed(0.74, func(gtx layout.Context) layout.Dimensions { return s.layoutWorkspace(gtx, snap) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Flexed(0.26, func(gtx layout.Context) layout.Dimensions { return s.layoutConsole(gtx, snap) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutStatusBar(gtx, snap) }),
			)
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return s.settings.Layout(gtx, s.ctrl, s.th, s.fonts, snap)
		}),
	)
}

func (s *Shell) handleClicks(gtx layout.Context, snap app.StateSnapshot) {
	if s.btnSettings.Clicked(gtx) {
		s.settings.Toggle()
	}
	if s.btnFormat.Clicked(gtx) {
		s.ctrl.ToggleRegisterDecimal()
	}
	if s.btnClearLogs.Clicked(gtx) {
		s.ctrl.ClearLogs()
	}
	if s.btnAsm.Clicked(gtx) {
		if kind, switched := s.ctrl.CycleAssembler(); switched {
			s.editor.SetText(toolchain.DefaultSource(kind))
			s.rehighlight()
		}
	}
	if s.btnRun.Clicked(gtx) {
		s.ctrl.RunBuildAndExec(s.editor.Text())
	}
	if s.btnDebug.Clicked(gtx) {
		s.ctrl.StartDebug(s.editor.Text())
	}
	if s.btnStep.Clicked(gtx) {
		s.ctrl.StepDebug("si")
	}
	if s.btnNext.Clicked(gtx) {
		s.ctrl.StepDebug("ni")
	}
	if s.btnContinue.Clicked(gtx) {
		s.ctrl.StepDebug("continue")
	}
	if s.btnStop.Clicked(gtx) {
		s.ctrl.StopDebug()
	}
}

func (s *Shell) layoutToolbar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.HeaderBg)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.th.Label(config.SectionMenu, font.Bold, "Ayra IDE").Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Pill(gtx, s.th, config.SectionMenu, "x86-64", p.PanelBg, p.Accent)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnRun, "▶ Run", p.Success, true)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnDebug, "● Debug", p.Accent, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !snap.Debugging {
							return layout.Dimensions{}
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStep, "Step (si)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnNext, "Next (ni)", p.Warning, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnContinue, "Continue", p.Success, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnStop, "■ Stop", p.Danger, false)
							}),
						)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnAsm, "ASM: "+strings.ToUpper(string(snap.Assembler)), p.Directive, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := "View: HEX"
						if snap.ShowDecimal {
							lbl = "View: DEC"
						}
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnFormat, lbl, p.Text, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.CompactButton(gtx, s.th, config.SectionMenu, &s.btnSettings, "Settings", p.Accent, s.settings.Open())
					}),
				)
			})
		},
	)
}

func (s *Shell) layoutWorkspace(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(0.64, func(gtx layout.Context) layout.Dimensions { return s.layoutEditorPane(gtx, snap) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.VDivider(gtx, p.Border) }),
		layout.Flexed(0.36, func(gtx layout.Context) layout.Dimensions { return s.layoutInspectorPane(gtx, snap) }),
	)
}

func (s *Shell) layoutEditorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	fileName := "main.s"
	if snap.Assembler == toolchain.KindNASM {
		fileName = "main.asm"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.PanelHeader(gtx, s.th, config.SectionWorkspace, fileName, fmt.Sprintf("%d breakpoints", len(snap.Breakpoints)))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					components.FillRect(gtx, p.EditorBg)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				},
				func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(4), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return s.editor.Layout(gtx, s.th.Shaper)
					})
				},
			)
		}),
	)
}

func (s *Shell) layoutInspectorPane(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	dbg := snap.Debug
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "RFLAGS", "Decoded CPU Flags")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutFlags(gtx, dbg.Flags) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "Idle — click Debug"
					if dbg.Running {
						sub = fmt.Sprintf("RIP 0x%x", dbg.RIP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionRegisters, "REGISTERS", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Flexed(0.62, func(gtx layout.Context) layout.Dimensions {
					return s.layoutRegisters(gtx, dbg.Registers, snap.ShowDecimal)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					sub := "RSP"
					if dbg.RSP != 0 {
						sub = fmt.Sprintf("RSP 0x%x", dbg.RSP)
					}
					return components.PanelHeader(gtx, s.th, config.SectionStack, "STACK", sub)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Flexed(0.38, func(gtx layout.Context) layout.Dimensions { return s.layoutStack(gtx, dbg.Stack) }),
			)
		},
	)
}

func (s *Shell) layoutFlags(gtx layout.Context, flags []debug.FlagEntry) layout.Dimensions {
	p := s.th.Palette
	if len(flags) == 0 {
		for _, name := range []string{"CF", "PF", "AF", "ZF", "SF", "DF", "OF"} {
			flags = append(flags, debug.FlagEntry{Name: name})
		}
	}
	return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(flags)*2)
		for i, f := range flags {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				bg, fg := p.FlagOffBg, p.FlagOffFg
				if f.Set {
					bg, fg = p.FlagOnBg, p.FlagOnFg
				}
				if f.Changed {
					fg = p.RegChanged
				}
				return components.Pill(gtx, s.th, config.SectionRegisters, f.Name, bg, fg)
			}))
			if i < len(flags)-1 {
				children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout))
			}
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (s *Shell) layoutRegisters(gtx layout.Context, regs []debug.RegisterEntry, dec bool) layout.Dimensions {
	p := s.th.Palette
	if len(regs) == 0 {
		for _, name := range []string{"RAX", "RBX", "RCX", "RDX", "RSI", "RDI", "RBP", "RSP", "R8", "R9", "R10", "R11", "R12", "R13", "R14", "R15", "RIP"} {
			regs = append(regs, debug.RegisterEntry{Name: name})
		}
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.regList).Layout(gtx, len(regs), func(gtx layout.Context, i int) layout.Dimensions {
			r := regs[i]
			valStr := fmt.Sprintf("0x%016X", r.Value)
			if dec {
				valStr = fmt.Sprintf("%d", int64(r.Value))
			}
			valColor := p.Text
			if r.Changed {
				valColor = p.RegChanged
			}
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Dp(unit.Dp(48))
						l := s.th.Label(config.SectionRegisters, font.Bold, r.Name)
						l.Color = p.Register
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionRegisters, font.Normal, valStr)
						l.Color = valColor
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !r.Changed {
							return layout.Dimensions{}
						}
						return components.Pill(gtx, s.th, config.SectionRegisters, "Δ", p.HeaderBg, p.RegChanged)
					}),
				)
			})
		})
	})
}

func (s *Shell) layoutStack(gtx layout.Context, slots []debug.StackSlot) layout.Dimensions {
	p := s.th.Palette
	if len(slots) == 0 {
		return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := s.th.Label(config.SectionStack, font.Normal, "Start Debug to inspect live stack frames.")
			l.Color = p.TextMuted
			return l.Layout(gtx)
		})
	}
	return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(s.th.Material, &s.stackList).Layout(gtx, len(slots), func(gtx layout.Context, i int) layout.Dimensions {
			slot := slots[i]
			l := s.th.Label(config.SectionStack, font.Normal, fmt.Sprintf("[rsp+0x%02x]  0x%016X", slot.Offset, slot.Value))
			if i == 0 {
				l.Color = p.Accent
			}
			return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
		})
	})
}

func (s *Shell) layoutConsole(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	badgeFg := p.TextMuted
	switch snap.StatusKind {
	case "ok":
		badgeFg = p.Success
	case "warn":
		badgeFg = p.Warning
	case "err":
		badgeFg = p.Danger
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.PanelBg)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Background{}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							components.FillRect(gtx, p.HeaderBg)
							return layout.Dimensions{Size: gtx.Constraints.Min}
						},
						func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := s.th.Label(config.SectionConsole, font.Bold, "CONSOLE & DIAGNOSTICS")
										l.Color = p.TextMuted
										return l.Layout(gtx)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.Pill(gtx, s.th, config.SectionConsole, snap.StatusText, p.PanelBg, badgeFg)
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return components.CompactButton(gtx, s.th, config.SectionConsole, &s.btnClearLogs, "Clear", p.TextMuted, false)
									}),
								)
							})
						},
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return components.HDivider(gtx, p.Border) }),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.List(s.th.Material, &s.consoleList).Layout(gtx, len(snap.Logs), func(gtx layout.Context, i int) layout.Dimensions {
							line := snap.Logs[i]
							l := s.th.Label(config.SectionConsole, font.Normal, line)
							switch {
							case strings.HasPrefix(line, "stdout │"):
								l.Color = p.Success
							case strings.HasPrefix(line, "stderr │"), strings.Contains(line, "ERROR"):
								l.Color = p.Danger
							case strings.HasPrefix(line, "[debug]"):
								l.Color = p.Warning
							}
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						})
					})
				}),
			)
		},
	)
}

func (s *Shell) layoutStatusBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	p := s.th.Palette
	line, col := s.editor.CaretPos()
	binInfo := "ELF64: —"
	if snap.BinarySize > 0 {
		binInfo = fmt.Sprintf("ELF64: %d B", snap.BinarySize)
	}
	left := fmt.Sprintf("Ln %d, Col %d   │   %s   │   %s", line+1, col+1, strings.ToUpper(string(snap.Assembler)), binInfo)
	right := fmt.Sprintf("Scale %.0f%%   │   %s", snap.Config.Accessibility.UIScale*100, p.Name)

	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			components.FillRect(gtx, p.HeaderBg)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, left)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := s.th.Label(config.SectionMenu, font.Normal, right)
						l.Color = p.TextMuted
						return l.Layout(gtx)
					}),
				)
			})
		},
	)
}
```

`internal/ui/panels/shell_test.go` (headless Gio layout smoke test across themes + settings modal):
```go
package panels_test

import (
	"image"
	"path/filepath"
	"testing"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/panels"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestShellLayoutAcrossThemesWithoutPanics(t *testing.T) {
	dir := t.TempDir()
	ctrl := app.NewController(
		config.DefaultConfig(),
		filepath.Join(dir, "config.json"),
		filepath.Join(dir, "themes"),
		toolchain.NewLinuxBackends(),
		debug.NewGDBEngine(),
		nil,
	)
	defer ctrl.Close()

	shell := panels.NewShell(ctrl, uitheme.NewFontRegistry())
	var ops op.Ops

	for _, id := range []string{"tokyo-night", "high-contrast-dark", "high-contrast-light"} {
		ctrl.UpdateConfig(func(c *config.Config) {
			c.Theme = id
			c.Accessibility.UIScale = 1.25
		})
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)),
		}
		dims := shell.Layout(gtx)
		if dims.Size != image.Pt(1280, 800) {
			t.Fatalf("theme %s: unexpected layout size %v", id, dims.Size)
		}
	}
}
```

- [ ] **Step 4: Create `cmd/ayra-ide/main.go`, update `Makefile` (`PKG := ./cmd/ayra-ide`), and remove obsolete PoC files**

`cmd/ayra-ide/main.go`:
```go
// Command ayra-ide launches the Ayra IDE native x86-64 Assembly IDE.
package main

import (
	"log"
	"os"

	"github.com/arthurdm10/ayra-ide/internal/app"
	"github.com/arthurdm10/ayra-ide/internal/config"
	"github.com/arthurdm10/ayra-ide/internal/debug"
	"github.com/arthurdm10/ayra-ide/internal/toolchain"
	"github.com/arthurdm10/ayra-ide/internal/ui/panels"
	uitheme "github.com/arthurdm10/ayra-ide/internal/ui/theme"

	gioapp "gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"
)

func main() {
	go func() {
		win := new(gioapp.Window)
		win.Option(
			gioapp.Title("Ayra IDE — x86-64"),
			gioapp.Size(unit.Dp(1280), unit.Dp(800)),
			gioapp.MinSize(unit.Dp(860), unit.Dp(540)),
		)
		if err := run(win); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()
	gioapp.Main()
}

func run(win *gioapp.Window) error {
	cfgPath, themesDir, err := config.DefaultPaths()
	if err != nil {
		cfgPath, themesDir = "", ""
	}
	cfg, warnings, _ := config.Load(cfgPath)

	fonts := uitheme.NewFontRegistry()
	fonts.DiscoverAsync(win.Invalidate)

	ctrl := app.NewController(
		cfg,
		cfgPath,
		themesDir,
		toolchain.NewLinuxBackends(),
		debug.NewGDBEngine(),
		win.Invalidate,
	)
	defer ctrl.Close()

	for _, w := range warnings {
		ctrl.AppendLog("[config] " + w)
	}

	shell := panels.NewShell(ctrl, fonts)
	var ops op.Ops

	for {
		switch e := win.Event().(type) {
		case gioapp.DestroyEvent:
			return e.Err
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			shell.Layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}
```

Remove replaced PoC files:
```bash
rm -f main.go internal/syntax/x86.go internal/theme/theme.go internal/debugger/gdb.go \
      internal/toolchain/builder.go internal/toolchain/builder_test.go \
      internal/ui/app.go internal/ui/gutter.go
rmdir internal/syntax internal/theme internal/debugger 2>/dev/null || true
```

- [ ] **Step 5: Verify full build, vet, and race-detector test suite**

Run: `make vet && make test-race && make build && ls -lh ayra-ide`
Expected: Zero vet warnings, all package tests PASS under `-race`, `./ayra-ide` binary compiles cleanly.

---

### Task 10: Milestone 1 Documentation (`docs/configuration.md`, `docs/theming.md`, `README.md`, `CHANGELOG.md`)

**Files:**
- Create: `docs/configuration.md`
- Create: `docs/theming.md`
- Modify: `README.md`
- Modify: `CHANGELOG.md`

- [ ] **Step 1: Write `docs/configuration.md`**

Document `$XDG_CONFIG_HOME/ayra-ide/config.json`, all 7 typed `fonts` sections (`menu`, `workspace`, `editor`, `registers`, `stack`, `memory`, `console`), clamping bounds (`size` 8–48 sp, `ui_scale` 0.75–2.5, `focus_ring_width_dp` 1–4), accessibility options (`high_contrast`, `ui_scale`, `focus_ring_width_dp`), system font discovery (`fc-list`) with `Go`/`Go Mono` fallback, and `toolchain`/`editor` settings.

- [ ] **Step 2: Write `docs/theming.md`**

Document the 5 built-in themes (`tokyo-night`, `gruvbox-dark`, `paper-light`, `high-contrast-dark`, `high-contrast-light`), custom theme JSON format under `~/.config/ayra-ide/themes/<id>.json`, `#RRGGBB`/`#RRGGBBAA` color format, partial `theme_overrides` in `config.json`, and the complete table of all 29 color token keys.

- [ ] **Step 3: Update `README.md` and `CHANGELOG.md`**

Link `docs/configuration.md` and `docs/theming.md` from `README.md` (updating "Current Status" from PoC to Milestone 1), and add Milestone 1 user-visible changes under `[Unreleased]` in `CHANGELOG.md`.

- [ ] **Step 4: Final verification check**

Run: `make vet && make test-race && make build`
Expected: All checks pass cleanly.
