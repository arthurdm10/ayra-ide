package main

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/arch/x86/xeddata"
)

// xedAllowedKeys is the exact set of object keys accepted by
// golang.org/x/arch/x86/xeddata.Reader.
var xedAllowedKeys = map[string]bool{
	"ICLASS":       true,
	"DISASM":       true,
	"DISASM_INTEL": true,
	"DISASM_ATTSV": true,
	"ATTRIBUTES":   true,
	"UNAME":        true,
	"CPL":          true,
	"CATEGORY":     true,
	"EXTENSION":    true,
	"EXCEPTIONS":   true,
	"ISA_SET":      true,
	"FLAGS":        true,
	"COMMENT":      true,
	"VERSION":      true,
	"REAL_OPCODE":  true,
	"OPERANDS":     true,
	"PATTERN":      true,
	"IFORM":        true,
}

type xedRawObj struct {
	iclass    string
	extension string
	isaSet    string
	category  string
	lines     []string
}

// ImportXED extracts AVX-512, VMX/VTX, VMFUNC, and APX instruction objects from
// an Intel XED repository checkout (either built obj/dgen or raw datafiles/)
// into outDir in the exact format accepted by x/arch/x86/xeddata.
func ImportXED(xedRoot, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create xed out dir: %w", err)
	}

	dgenDir := filepath.Join(xedRoot, "obj", "dgen")
	datafilesDir := filepath.Join(xedRoot, "datafiles")

	var isaFiles []string
	if fi, err := os.Stat(filepath.Join(dgenDir, "all-dec-instructions.txt")); err == nil && !fi.IsDir() {
		isaFiles = []string{filepath.Join(dgenDir, "all-dec-instructions.txt")}
		copyIfExists(filepath.Join(dgenDir, "all-widths.txt"), filepath.Join(outDir, "all-widths.txt"))
		copyIfExists(filepath.Join(dgenDir, "all-element-types.txt"), filepath.Join(outDir, "all-element-types.txt"))
		copyIfExists(filepath.Join(dgenDir, "all-state.txt"), filepath.Join(outDir, "all-state.txt"))
		copyIfExists(filepath.Join(dgenDir, "all-extra-widths.txt"), filepath.Join(outDir, "all-extra-widths.txt"))
	} else {
		if _, err := os.Stat(datafilesDir); err != nil {
			return fmt.Errorf("xed root missing both obj/dgen and datafiles: %w", err)
		}
		// Copy metadata files under the names xeddata.NewDatabase expects.
		copyIfExists(filepath.Join(datafilesDir, "xed-operand-width.txt"), filepath.Join(outDir, "all-widths.txt"))
		copyIfExists(filepath.Join(datafilesDir, "xed-operand-element-type-enum-base.txt"), filepath.Join(outDir, "all-element-types.txt"))
		copyIfExists(filepath.Join(datafilesDir, "xed-state-bits.txt"), filepath.Join(outDir, "all-state.txt"))
		if _, err := os.Stat(filepath.Join(outDir, "all-extra-widths.txt")); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(filepath.Join(outDir, "all-extra-widths.txt"), nil, 0o644)
		}

		// Collect instruction definition files from relevant directories.
		isaFiles = collectXEDISAFiles(datafilesDir)
	}

	if len(isaFiles) == 0 {
		return errors.New("no XED instruction files found")
	}

	var objs []xedRawObj
	for _, fpath := range isaFiles {
		extracted, err := extractObjectsFromFile(fpath)
		if err != nil {
			return fmt.Errorf("extract %s: %w", fpath, err)
		}
		objs = append(objs, extracted...)
	}

	// Deterministic sort by (iclass, extension, isaSet, joined lines).
	slices.SortFunc(objs, func(a, b xedRawObj) int {
		if c := cmp.Compare(a.iclass, b.iclass); c != 0 {
			return c
		}
		if c := cmp.Compare(a.extension, b.extension); c != 0 {
			return c
		}
		if c := cmp.Compare(a.isaSet, b.isaSet); c != 0 {
			return c
		}
		return cmp.Compare(strings.Join(a.lines, "\n"), strings.Join(b.lines, "\n"))
	})

	var buf bytes.Buffer
	buf.WriteString("# Extracted from Intel XED (Apache-2.0) for Ayra IDE ISA table generation.\n")
	buf.WriteString("# Filtered to AVX-512, VMX/VTX, VMFUNC, and APX instruction objects.\n\n")
	for _, o := range objs {
		buf.WriteString("{\n")
		for _, line := range o.lines {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
		buf.WriteString("}\n")
	}

	extPath := filepath.Join(outDir, "xed-extensions.txt")
	if err := os.WriteFile(extPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", extPath, err)
	}

	// Validate round-trip parsing through xeddata.
	if _, err := xeddata.NewDatabase(outDir); err != nil {
		return fmt.Errorf("validate xed database: %w", err)
	}
	f, err := os.Open(extPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := xeddata.NewReader(f).ReadAll(); err != nil {
		return fmt.Errorf("validate xed-extensions.txt: %w", err)
	}
	return nil
}

func copyIfExists(src, dst string) {
	data, err := os.ReadFile(src)
	if err != nil {
		return
	}
	_ = os.WriteFile(dst, data, 0o644)
}

func collectXEDISAFiles(datafilesDir string) []string {
	var files []string
	// Top-level base ISA file (contains VMX/VTX instructions).
	baseISA := filepath.Join(datafilesDir, "xed-isa.txt")
	if _, err := os.Stat(baseISA); err == nil {
		files = append(files, baseISA)
	}

	targetDirs := []string{
		"avx512f",
		"avx512cd",
		"avx512-skx",
		"avx512ifma",
		"avx512vbmi",
		"avx512-bf16",
		"avx512-fp16",
		"apx-f",
		"hsw",
	}
	for _, sub := range targetDirs {
		dir := filepath.Join(datafilesDir, sub)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			if strings.Contains(name, "isa") && strings.HasSuffix(name, ".txt") && !strings.Contains(name, "enc") {
				files = append(files, p)
			}
			return nil
		})
	}
	slices.Sort(files)
	return files
}

func extractObjectsFromFile(path string) ([]xedRawObj, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var (
		objs     []xedRawObj
		inBlock  bool
		block    []string
		contLine string
	)

	flushLine := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "#") {
			return
		}
		if !inBlock {
			if raw == "{" {
				inBlock = true
				block = block[:0]
			}
			return
		}
		if raw == "}" {
			inBlock = false
			if obj, ok := normalizeXEDBlock(block); ok {
				objs = append(objs, obj)
			}
			block = block[:0]
			return
		}
		block = append(block, raw)
	}

	for scanner.Scan() {
		line := scanner.Text()
		if trimmed, hasCont := strings.CutSuffix(strings.TrimRight(line, " \t"), "\\"); hasCont {
			contLine += trimmed + " "
			continue
		}
		if contLine != "" {
			line = contLine + line
			contLine = ""
		}
		flushLine(line)
	}
	if contLine != "" {
		flushLine(contLine)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return objs, nil
}

func normalizeXEDBlock(rawLines []string) (xedRawObj, bool) {
	var (
		obj        xedRawObj
		realOpcode = "Y"
		patterns   []string
		operands   []string
		iforms     []string
		kept       []string
	)

	for _, line := range rawLines {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if !xedAllowedKeys[key] {
			continue
		}
		switch key {
		case "ICLASS":
			obj.iclass = val
		case "EXTENSION":
			obj.extension = val
		case "ISA_SET":
			obj.isaSet = val
		case "CATEGORY":
			obj.category = val
		case "REAL_OPCODE":
			realOpcode = val
		case "PATTERN":
			patterns = append(patterns, val)
			continue
		case "OPERANDS":
			operands = append(operands, val)
			continue
		case "IFORM":
			iforms = append(iforms, val)
			continue
		}
		kept = append(kept, key+": "+val)
	}

	if obj.iclass == "" || strings.EqualFold(realOpcode, "N") {
		return xedRawObj{}, false
	}
	if !wantXEDObject(obj.extension, obj.isaSet, obj.category, obj.iclass) {
		return xedRawObj{}, false
	}
	if len(patterns) == 0 || len(patterns) != len(operands) {
		return xedRawObj{}, false
	}

	// Filter out 32-bit-only patterns when keeping 64-bit relevant encodings.
	var keptInsts int
	for i := range patterns {
		if strings.Contains(patterns[i], "not64") {
			continue
		}
		kept = append(kept, "PATTERN: "+patterns[i])
		kept = append(kept, "OPERANDS: "+operands[i])
		if i < len(iforms) {
			kept = append(kept, "IFORM: "+iforms[i])
		}
		keptInsts++
	}
	if keptInsts == 0 {
		return xedRawObj{}, false
	}

	obj.lines = kept
	return obj, true
}

func wantXEDObject(ext, isaSet, cat, iclass string) bool {
	uExt := strings.ToUpper(ext)
	uISA := strings.ToUpper(isaSet)
	uCat := strings.ToUpper(cat)
	uIclass := strings.ToUpper(iclass)

	for _, needle := range []string{"AVX512", "VMX", "VTX", "VMFUNC", "APX"} {
		if strings.Contains(uExt, needle) || strings.Contains(uISA, needle) || strings.Contains(uCat, needle) {
			return true
		}
	}
	// Include k-register mask ops (kmovw/kandw/etc.) alongside AVX-512.
	if strings.HasPrefix(uIclass, "K") && strings.Contains(uCat, "KMASK") {
		return true
	}
	return false
}
