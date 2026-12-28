// Package config manages headless user configuration, accessibility bounds,
// per-section typography settings, and atomic JSON persistence. It also owns the
// color themes: built-in and custom palettes, overrides, contrast rules, and the
// import of VS Code themes.
//
// It intentionally contains zero UI or rendering imports so settings logic
// remains pure Go and unit-testable without a display server.
package config

import (
	"cmp"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	currentSchemaVersion = 1
	defaultThemeName     = "tokyo-night"
	defaultAssembler     = "gas"

	// KeymapVSCode is the default keymap preset.
	KeymapVSCode = "vscode"
	// KeymapJetBrains swaps the debug keys for the IntelliJ ones.
	KeymapJetBrains = "jetbrains"
	// KeymapGDB keeps the VS Code keys and adds panel-only GDB TUI letters.
	KeymapGDB = "gdb"

	minUIScale       float32 = 0.75
	maxUIScale       float32 = 2.5
	defaultUIScale   float32 = 1.0
	minFocusRingDp   float32 = 1.0
	maxFocusRingDp   float32 = 4.0
	minFontSize      float32 = 8.0
	maxFontSize      float32 = 48.0
	minLineHeight    float32 = 1.0
	maxLineHeight    float32 = 2.5
	minRunTimeoutSec         = 0 // 0 means no limit
	maxRunTimeoutSec         = 120
	minTabWidth              = 1
	maxTabWidth              = 16
	minAITimeoutSec          = 5
	maxAITimeoutSec          = 600
	configAppDirName         = "ayra-ide"
	configFileName           = "config.json"
	themesSubdirName         = "themes"
)

// FontSection identifies one of the fixed IDE regions with independent
// typography settings so UI panels resolve fonts with compile-time safety.
type FontSection string

// Supported IDE typography sections.
const (
	SectionMenu      FontSection = "menu"
	SectionWorkspace FontSection = "workspace"
	SectionEditor    FontSection = "editor"
	SectionRegisters FontSection = "registers"
	SectionStack     FontSection = "stack"
	SectionMemory    FontSection = "memory"
	SectionConsole   FontSection = "console"
	SectionExplain   FontSection = "explain"
)

// AllFontSections returns all 8 supported typography sections in display order.
// A fresh slice is returned on each call so callers cannot mutate package state.
func AllFontSections() []FontSection {
	return []FontSection{
		SectionMenu,
		SectionWorkspace,
		SectionEditor,
		SectionRegisters,
		SectionStack,
		SectionMemory,
		SectionConsole,
		SectionExplain,
	}
}

// Label returns the human-readable section title shown in Settings.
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
	case SectionExplain:
		return "AI Explain"
	default:
		return string(s)
	}
}

// IsMonospaceDefault reports whether this section defaults to a monospace
// fallback typeface when a configured font is missing or unset.
func (s FontSection) IsMonospaceDefault() bool {
	return s != SectionMenu && s != SectionWorkspace
}

// FontConfig defines typography preferences for a single IDE section.
type FontConfig struct {
	Family     string  `json:"family"`
	Size       float32 `json:"size"`
	LineHeight float32 `json:"line_height"`
}

// FontsConfig groups independent typography settings for all 8 IDE regions.
type FontsConfig struct {
	Menu      FontConfig `json:"menu"`
	Workspace FontConfig `json:"workspace"`
	Editor    FontConfig `json:"editor"`
	Registers FontConfig `json:"registers"`
	Stack     FontConfig `json:"stack"`
	Memory    FontConfig `json:"memory"`
	Console   FontConfig `json:"console"`
	Explain   FontConfig `json:"explain"`
}

// AccessibilityConfig holds global scaling, focus-indicator, and contrast preferences.
type AccessibilityConfig struct {
	UIScale          float32 `json:"ui_scale"`
	FocusRingWidthDp float32 `json:"focus_ring_width_dp"`
	HighContrast     bool    `json:"high_contrast"`
	// ReduceMotion keeps text carets steady instead of blinking.
	ReduceMotion bool `json:"reduce_motion"`
	// DimUnfocused recedes the header strips of panels that do not hold focus
	// and keeps a focus ring on the one that does. Content text is never
	// dimmed, so it keeps its contrast.
	DimUnfocused bool `json:"dim_unfocused"`
}

// ToolchainConfig holds default assembler selection and program execution limits.
type ToolchainConfig struct {
	DefaultAssembler string `json:"default_assembler"`
	RunTimeoutSec    int    `json:"run_timeout_sec"` // processor seconds a Run may use; 0 = no limit
}

// EditorConfig controls indentation behavior in the assembly code editor.
type EditorConfig struct {
	TabWidth int  `json:"tab_width"`
	SoftTabs bool `json:"soft_tabs"`
	// ShowMachineCode shows the assembled bytes of each line beside the
	// editor text after a build (command Toggle Machine-Code Bytes).
	ShowMachineCode bool `json:"show_machine_code"`
}

// DebugConfig holds debugger preferences.
type DebugConfig struct {
	// ABICheck reports System V ABI violations in the Console and banner
	// while stepping. Missing from older files, it defaults to true.
	ABICheck bool `json:"abi_check"`
	// Annotations applies the WATCH, ASSERT and LOG comments of the built file
	// and its includes to debug sessions. Missing from older files, it defaults
	// to true.
	Annotations bool `json:"annotations"`
}

// DefaultAIBaseURL is the local Ollama endpoint, so the default sends nothing
// off the machine.
const DefaultAIBaseURL = "http://localhost:11434/v1"

// AI providers accepted in AIConfig.Provider; unknown values normalize to
// AIProviderHTTP.
const (
	AIProviderHTTP   = "http"
	AIProviderClaude = "claude"
	AIProviderCodex  = "codex"
)

// AIConfig holds the opt-in "Explain with AI" preferences. The API key is
// deliberately absent so it is never written to disk.
type AIConfig struct {
	// Enabled is false unless the user turns it on.
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"`
	// BaseURL and Model apply to AIProviderHTTP only.
	BaseURL    string `json:"base_url"`
	Model      string `json:"model"`
	TimeoutSec int    `json:"timeout_sec"`
}

// Config is the root persisted user configuration schema for Ayra IDE.
type Config struct {
	Version int    `json:"version"`
	Theme   string `json:"theme"`
	// KeymapPreset selects the shortcut table: KeymapVSCode (default),
	// KeymapJetBrains or KeymapGDB. Unknown values normalize to KeymapVSCode.
	KeymapPreset string `json:"keymap_preset"`
	// Keybindings maps command IDs to chords that replace the preset's key; ""
	// removes the key. internal/app validates them, because this package does
	// not know the commands.
	Keybindings    map[string]string   `json:"keybindings,omitempty"`
	ThemeOverrides map[string]string   `json:"theme_overrides,omitempty"`
	Accessibility  AccessibilityConfig `json:"accessibility"`
	Fonts          FontsConfig         `json:"fonts"`
	Toolchain      ToolchainConfig     `json:"toolchain"`
	Editor         EditorConfig        `json:"editor"`
	Debug          DebugConfig         `json:"debug"`
	AI             AIConfig            `json:"ai"`
}

// DefaultConfig returns a valid baseline configuration using bundled Go fonts
// and the tokyo-night theme.
func DefaultConfig() Config {
	return Config{
		Version:      currentSchemaVersion,
		Theme:        defaultThemeName,
		KeymapPreset: KeymapVSCode,
		Accessibility: AccessibilityConfig{
			UIScale:          defaultUIScale,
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
			Explain:   FontConfig{Family: "Go Mono", Size: 13.0, LineHeight: 1.45},
		},
		Toolchain: ToolchainConfig{
			DefaultAssembler: defaultAssembler,
			RunTimeoutSec:    5,
		},
		Editor: EditorConfig{
			TabWidth: 4,
			SoftTabs: true,
		},
		Debug: DebugConfig{ABICheck: true, Annotations: true},
		AI:    AIConfig{Provider: AIProviderHTTP, BaseURL: DefaultAIBaseURL, TimeoutSec: 120},
	}
}

// Clone returns a deep copy of c so callers can modify ThemeOverrides and
// Keybindings without mutating shared configuration snapshots.
func (c Config) Clone() Config {
	out := c
	out.ThemeOverrides = maps.Clone(c.ThemeOverrides)
	out.Keybindings = maps.Clone(c.Keybindings)
	return out
}

// KeymapPresets returns the built-in keymap preset IDs in display order.
func KeymapPresets() []string {
	return []string{KeymapVSCode, KeymapJetBrains, KeymapGDB}
}

// KeymapPresetName returns the display name of a keymap preset, or id itself
// when it is not one of KeymapPresets.
func KeymapPresetName(id string) string {
	switch id {
	case KeymapVSCode:
		return "VS Code"
	case KeymapJetBrains:
		return "JetBrains"
	case KeymapGDB:
		return "GDB"
	default:
		return id
	}
}

// normalizeKeymapPreset trims and lower-cases p and falls back to KeymapVSCode
// for an empty or unknown value, so a hand-edited config never breaks key setup.
func normalizeKeymapPreset(p string) string {
	p = strings.ToLower(strings.TrimSpace(p))
	if slices.Contains(KeymapPresets(), p) {
		return p
	}
	return KeymapVSCode
}

// FontFor returns the typography configuration for sec, falling back to the
// editor section if sec is unrecognized.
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
	case SectionExplain:
		return c.Fonts.Explain
	default:
		return c.Fonts.Editor
	}
}

// SetFont updates the typography configuration for sec. Unknown sections are ignored.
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
	case SectionExplain:
		c.Fonts.Explain = fc
	}
}

// EffectiveFontSize returns the font size for sec in scale-independent sp,
// clamped to [8.0, 48.0]. It does not apply Accessibility.UIScale: the UI
// scales the Gio metric once, so multiplying here would scale text twice.
func (c Config) EffectiveFontSize(sec FontSection) float32 {
	size := c.FontFor(sec).Size
	if isNonFinite(size) {
		size = DefaultConfig().FontFor(sec).Size
	}
	return min(max(size, minFontSize), maxFontSize)
}

// StepUIScale moves scale by steps zoom increments of 0.1 and clamps to the
// supported range. A scale off the 0.1 grid, such as the 0.75 floor, first
// moves to the next grid point in the direction of the step, so zooming in
// and out stays reversible. A non-finite or non-positive scale counts as the
// default, so a corrupt value cannot wedge the zoom keys.
func StepUIScale(scale float32, steps int) float32 {
	if isNonFinite(scale) || scale <= 0 {
		scale = defaultUIScale
	}
	tenths := float64(scale) * 10
	base := math.Round(tenths)
	// float32 values such as 0.8 sit a hair off the grid; only snap a real gap.
	if math.Abs(tenths-base) > 1e-3 {
		switch {
		case steps > 0:
			base = math.Floor(tenths)
		case steps < 0:
			base = math.Ceil(tenths)
		}
	}
	stepped := float32(base+float64(steps)) / 10
	return min(max(stepped, minUIScale), maxUIScale)
}

// Normalize validates and clamps all fields of cfg onto safe bounds, filling
// empty strings and invalid values from DefaultConfig.
func Normalize(cfg Config) Config {
	def := DefaultConfig()
	out := cfg.Clone()

	if out.Version <= 0 {
		out.Version = def.Version
	}
	out.Theme = cmp.Or(strings.TrimSpace(out.Theme), def.Theme)
	out.KeymapPreset = normalizeKeymapPreset(out.KeymapPreset)

	out.Accessibility.UIScale = normalizeUIScale(out.Accessibility.UIScale)
	if isNonFinite(out.Accessibility.FocusRingWidthDp) {
		out.Accessibility.FocusRingWidthDp = def.Accessibility.FocusRingWidthDp
	} else {
		out.Accessibility.FocusRingWidthDp = min(max(out.Accessibility.FocusRingWidthDp, minFocusRingDp), maxFocusRingDp)
	}

	for _, sec := range AllFontSections() {
		fc := out.FontFor(sec)
		defFC := def.FontFor(sec)

		fc.Family = cmp.Or(strings.TrimSpace(fc.Family), defFC.Family)
		if isNonFinite(fc.Size) {
			fc.Size = defFC.Size
		} else {
			fc.Size = min(max(fc.Size, minFontSize), maxFontSize)
		}
		if isNonFinite(fc.LineHeight) {
			fc.LineHeight = defFC.LineHeight
		} else {
			fc.LineHeight = min(max(fc.LineHeight, minLineHeight), maxLineHeight)
		}
		out.SetFont(sec, fc)
	}

	asm := strings.ToLower(strings.TrimSpace(out.Toolchain.DefaultAssembler))
	if asm != "gas" && asm != "nasm" && asm != "clang" {
		asm = def.Toolchain.DefaultAssembler
	}
	out.Toolchain.DefaultAssembler = asm
	out.Toolchain.RunTimeoutSec = min(max(out.Toolchain.RunTimeoutSec, minRunTimeoutSec), maxRunTimeoutSec)
	out.Editor.TabWidth = min(max(out.Editor.TabWidth, minTabWidth), maxTabWidth)

	out.AI.BaseURL = normalizeAIBaseURL(out.AI.BaseURL)
	out.AI.Provider = strings.ToLower(strings.TrimSpace(out.AI.Provider))
	switch out.AI.Provider {
	case AIProviderHTTP, AIProviderClaude, AIProviderCodex:
	default:
		out.AI.Provider = AIProviderHTTP
	}
	out.AI.Model = strings.TrimSpace(out.AI.Model)
	out.AI.TimeoutSec = min(max(out.AI.TimeoutSec, minAITimeoutSec), maxAITimeoutSec)

	return out
}

// normalizeAIBaseURL falls back to DefaultAIBaseURL for anything that is not an
// http(s) URL with a host, or that embeds credentials, which would end up on
// disk and on screen. A query (where keys also go) or a fragment is rejected
// too: the request path is appended to the URL.
func normalizeAIBaseURL(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.ContainsAny(s, "?#") {
		return DefaultAIBaseURL
	}
	return s
}

// DefaultPaths resolves the standard per-user config.json path and custom
// themes directory under os.UserConfigDir()/ayra-ide.
func DefaultPaths() (configPath, themesDir string, err error) {
	baseDir, err := os.UserConfigDir()
	if err != nil {
		return "", "", fmt.Errorf("resolve user config directory: %w", err)
	}
	appDir := filepath.Join(baseDir, configAppDirName)
	return filepath.Join(appDir, configFileName), filepath.Join(appDir, themesSubdirName), nil
}

// Load reads and normalizes a JSON configuration file from path.
//
// If path does not exist, Load returns DefaultConfig with no warnings or error.
// If the file contains invalid JSON, Load renames it to
// <path>.corrupt-<YYYYMMDD-HHMMSS> so the next Save cannot overwrite it, and
// returns DefaultConfig alongside a non-empty warnings slice and a nil error
// so startup is never blocked. Other I/O errors are returned wrapped.
func Load(path string) (Config, []string, error) {
	cleanPath := filepath.Clean(path)
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil, nil
		}
		return DefaultConfig(), nil, fmt.Errorf("read config %q: %w", cleanPath, err)
	}

	cfg := DefaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		backupPath := fmt.Sprintf("%s.corrupt-%s", cleanPath, time.Now().Format("20060102-150405"))
		var warn string
		if renameErr := os.Rename(cleanPath, backupPath); renameErr != nil {
			warn = fmt.Sprintf("failed to parse config %q (%v); could not back it up (%v); using defaults", cleanPath, err, renameErr)
		} else {
			warn = fmt.Sprintf("failed to parse config %q (%v); moved it to %q and using defaults", cleanPath, err, backupPath)
		}
		return DefaultConfig(), []string{warn}, nil
	}
	return Normalize(cfg), nil, nil
}

// Save normalizes cfg and writes it atomically to path using deterministic,
// indented JSON terminated with a newline. Parent directories are created as needed.
func Save(path string, cfg Config) error {
	normalized := Normalize(cfg)
	data, err := json.Marshal(&normalized, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	return writeFileAtomic(path, append(data, '\n'))
}

// writeFileAtomic replaces the file at path with data, so that a crash leaves
// either the old content or the new. Parent directories are created as needed.
func writeFileAtomic(path string, data []byte) error {
	cleanPath := filepath.Clean(path)
	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, cleanPath); err != nil {
		return fmt.Errorf("replace %q: %w", cleanPath, err)
	}
	renamed = true
	return nil
}

func normalizeUIScale(scale float32) float32 {
	if scale <= 0 || isNonFinite(scale) {
		return defaultUIScale
	}
	return min(max(scale, minUIScale), maxUIScale)
}

func isNonFinite(v float32) bool {
	f := float64(v)
	return math.IsNaN(f) || math.IsInf(f, 0)
}
