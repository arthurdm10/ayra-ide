package toolchain

import (
	"context"
	"os/exec"
)

// NASMBackend assembles and links Linux x86-64 ELF64 binaries using nasm and ld.
type NASMBackend struct{}

var _ Backend = NASMBackend{}

// Kind returns KindNASM.
func (NASMBackend) Kind() Kind { return KindNASM }

// Available reports whether both nasm and ld are installed on PATH.
func (NASMBackend) Available() bool {
	if _, err := exec.LookPath("nasm"); err != nil {
		return false
	}
	_, err := exec.LookPath("ld")
	return err == nil
}

// Build assembles the requested source with nasm (-Xgnu -f elf64 -g -F dwarf)
// and links a non-PIE ELF64 binary with ld (or gcc -no-pie -g when req.LinkLibc
// is true). -Xgnu emits GNU-formatted diagnostics matching ParseDiagnostic.
func (NASMBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindNASM, ".asm", "nasm", []string{"-Xgnu", "-f", "elf64", "-g", "-F", "dwarf"}, req)
}
