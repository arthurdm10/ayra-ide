// Package theme resolves headless configuration palettes and per-section
// typography into Gio rendering styles, text shapers, and gvcode syntax color schemes.
package theme

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
)

const (
	builtinSansFamily    = "Go"
	builtinMonoFamily    = "Go Mono"
	maxFontFileBytes     = 32 << 20 // 32 MiB cap to avoid OOM on malformed font files
	fontDiscoveryTimeout = 4 * time.Second
)

// FontRegistry manages bundled Go fonts alongside lazily loaded system fonts
// discovered asynchronously via fontconfig. All methods are safe for concurrent use.
type FontRegistry struct {
	mu          sync.RWMutex
	families    []string
	familyFiles map[string][]string
	loadedFaces map[string][]font.FontFace
	shaper      *text.Shaper
	loadedKeys  []string
}

// NewFontRegistry returns a FontRegistry preloaded with Gio's bundled Go and
// Go Mono font faces so rendering works immediately without external system fonts.
func NewFontRegistry() *FontRegistry {
	base := slices.Clone(gofont.Collection())
	return &FontRegistry{
		families:    []string{builtinSansFamily, builtinMonoFamily},
		familyFiles: make(map[string][]string),
		loadedFaces: make(map[string][]font.FontFace),
		shaper:      text.NewShaper(text.WithCollection(base)),
	}
}

// DiscoverAsync scans installed system fonts off the UI thread using fontconfig
// (`fc-list`) with a bounded timeout, updates the registry's available family
// list, and invokes onDone (if non-nil) once discovery completes.
func (r *FontRegistry) DiscoverAsync(onDone func()) {
	go func() {
		defer func() {
			if onDone != nil {
				onDone()
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), fontDiscoveryTimeout)
		defer cancel()

		cmd := exec.CommandContext(ctx, "fc-list", "--format=%{family}\t%{file}\n")
		out, err := cmd.Output()
		if err != nil {
			return
		}
		r.applyDiscovered(parseFontconfigOutput(string(out)))
	}()
}

// Families returns all known font family names in display order, always starting
// with "Go" and "Go Mono" followed by sorted discovered external families.
// The returned slice is a defensive copy.
func (r *FontRegistry) Families() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.families)
}

// EnsureFamilies lazily parses any requested external font families from disk,
// caches their OpenType faces, and rebuilds the underlying Gio text.Shaper only
// when the active set of loaded external families changes.
//
// It returns the active text.Shaper, a map indicating which requested (and
// built-in) families are ready for shaping, and any non-fatal warnings produced
// while loading external font files.
func (r *FontRegistry) EnsureFamilies(requested []string) (*text.Shaper, map[string]bool, []string) {
	available := map[string]bool{
		builtinSansFamily: true,
		builtinMonoFamily: true,
	}

	var externalReq []string
	for _, raw := range requested {
		fam := strings.TrimSpace(raw)
		if fam == "" || isBuiltinFamily(fam) {
			continue
		}
		externalReq = append(externalReq, fam)
	}
	slices.Sort(externalReq)
	externalReq = slices.Compact(externalReq)

	// Identify which external families are not yet cached and snapshot their file
	// paths so disk I/O and OpenType parsing run without holding r.mu.
	toLoad := make(map[string][]string)
	r.mu.RLock()
	for _, fam := range externalReq {
		if len(r.loadedFaces[fam]) > 0 {
			continue
		}
		if paths := r.familyFiles[fam]; len(paths) > 0 {
			toLoad[fam] = slices.Clone(paths)
		}
	}
	r.mu.RUnlock()

	var warnings []string
	newlyLoaded := make(map[string][]font.FontFace, len(toLoad))
	for _, fam := range slices.Sorted(maps.Keys(toLoad)) {
		faces, loadWarns := loadFamilyFaces(fam, toLoad[fam])
		if len(faces) > 0 {
			newlyLoaded[fam] = faces
		} else {
			warnings = append(warnings, loadWarns...)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for fam, faces := range newlyLoaded {
		if len(r.loadedFaces[fam]) == 0 {
			r.loadedFaces[fam] = faces
		}
	}

	var activeKeys []string
	for _, fam := range externalReq {
		if len(r.loadedFaces[fam]) > 0 {
			available[fam] = true
			activeKeys = append(activeKeys, fam)
		}
	}

	if r.shaper == nil || !slices.Equal(r.loadedKeys, activeKeys) {
		base := gofont.Collection()
		totalFaces := len(base)
		for _, fam := range activeKeys {
			totalFaces += len(r.loadedFaces[fam])
		}
		collection := make([]font.FontFace, 0, totalFaces)
		collection = append(collection, base...)
		for _, fam := range activeKeys {
			collection = append(collection, r.loadedFaces[fam]...)
		}
		r.shaper = text.NewShaper(text.WithCollection(collection))
		r.loadedKeys = activeKeys
	}

	return r.shaper, available, warnings
}

func (r *FontRegistry) applyDiscovered(parsed map[string][]string) {
	externalFiles := make(map[string][]string, len(parsed))
	for fam, paths := range parsed {
		if isBuiltinFamily(fam) || len(paths) == 0 {
			continue
		}
		externalFiles[fam] = slices.Clone(paths)
	}

	externalNames := slices.Sorted(maps.Keys(externalFiles))
	families := make([]string, 0, 2+len(externalNames))
	families = append(families, builtinSansFamily, builtinMonoFamily)
	families = append(families, externalNames...)

	r.mu.Lock()
	r.familyFiles = externalFiles
	r.families = families
	r.mu.Unlock()
}

func parseFontconfigOutput(out string) map[string][]string {
	result := make(map[string][]string)
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		familiesRaw, fileRaw, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}

		filePath := strings.TrimSpace(fileRaw)
		if !isValidFontFilePath(filePath) {
			continue
		}
		cleanPath := filepath.Clean(filePath)

		for part := range strings.SplitSeq(familiesRaw, ",") {
			fam := strings.TrimSpace(part)
			if fam == "" {
				continue
			}
			if !slices.Contains(result[fam], cleanPath) {
				result[fam] = append(result[fam], cleanPath)
			}
		}
	}

	for fam, paths := range result {
		slices.Sort(paths)
		result[fam] = slices.Compact(paths)
	}
	return result
}

func isValidFontFilePath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\x00') || !filepath.IsAbs(p) {
		return false
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".ttf", ".otf", ".ttc":
		return true
	default:
		return false
	}
}

func isBuiltinFamily(fam string) bool {
	return fam == builtinSansFamily || fam == builtinMonoFamily
}

func loadFamilyFaces(fam string, paths []string) ([]font.FontFace, []string) {
	var faces []font.FontFace
	var warnings []string

	for _, p := range paths {
		data, err := readRegularFontFile(p)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("failed to read font %q (%s): %v", fam, p, err))
			continue
		}
		parsed, err := opentype.ParseCollection(data)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("failed to parse font %q (%s): %v", fam, p, err))
			continue
		}
		for i := range parsed {
			parsed[i].Font.Typeface = font.Typeface(fam)
		}
		faces = append(faces, parsed...)
	}

	return faces, warnings
}

func readRegularFontFile(path string) ([]byte, error) {
	if !isValidFontFilePath(path) {
		return nil, fmt.Errorf("invalid font path %q", path)
	}
	cleanPath := filepath.Clean(path)

	// Stat before Open so non-regular files (such as directories or FIFOs) are
	// rejected without blocking.
	preInfo, err := os.Stat(cleanPath)
	if err != nil {
		return nil, err
	}
	if !preInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if preInfo.Size() > maxFontFileBytes {
		return nil, fmt.Errorf("exceeds maximum size of %d bytes", maxFontFileBytes)
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if info.Size() > maxFontFileBytes {
		return nil, fmt.Errorf("exceeds maximum size of %d bytes", maxFontFileBytes)
	}

	data, err := io.ReadAll(io.LimitReader(f, maxFontFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFontFileBytes {
		return nil, fmt.Errorf("exceeds maximum size of %d bytes", maxFontFileBytes)
	}
	return data, nil
}
