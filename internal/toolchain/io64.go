package toolchain

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

// bundledIncludeDir is the directory inside the build directory that holds the
// bundled include files.
const bundledIncludeDir = "_asmide_inc"

//go:embed io64/io64.inc
var bundledIO64NASM string

//go:embed io64/io64.s
var bundledIO64GAS string

// BundledIncludeNames returns the filenames of the built-in zero-libc I/O
// macro libraries bundled into the IDE binary.
func BundledIncludeNames() []string {
	return []string{"io64.inc", "io64.s"}
}

// BundledInclude returns the source text of a bundled I/O include file by
// exact filename ("io64.inc" or "io64.s"). Path traversal names return false.
func BundledInclude(name string) (string, bool) {
	switch name {
	case "io64.inc":
		return bundledIO64NASM, true
	case "io64.s":
		return bundledIO64GAS, true
	default:
		return "", false
	}
}

// materializeBundledIncludes writes the bundled I/O include files into
// workDir/_asmide_inc so assemblers find them via a trailing -I flag that
// user workspace files can shadow, and BuildResult.Cleanup deletes them.
func materializeBundledIncludes(workDir string) (string, error) {
	incDir := filepath.Join(workDir, bundledIncludeDir)
	if err := os.MkdirAll(incDir, 0o700); err != nil {
		return "", fmt.Errorf("create bundled include dir: %w", err)
	}
	for _, name := range BundledIncludeNames() {
		content, _ := BundledInclude(name)
		if err := os.WriteFile(filepath.Join(incDir, name), []byte(content), 0o600); err != nil {
			return "", fmt.Errorf("write bundled include %s: %w", name, err)
		}
	}
	return incDir, nil
}
