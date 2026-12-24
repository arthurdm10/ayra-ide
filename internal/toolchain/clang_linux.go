package toolchain

import (
	"context"
	"os/exec"
)

// ClangBackend assembles GAS-syntax sources with Clang's integrated assembler
// and links Linux x86-64 ELF64 binaries with GNU ld.
type ClangBackend struct{}

var _ Backend = ClangBackend{}

// Kind returns KindClang.
func (ClangBackend) Kind() Kind { return KindClang }

// Available reports whether both clang and ld are installed on PATH.
func (ClangBackend) Available() bool {
	if _, err := exec.LookPath("clang"); err != nil {
		return false
	}
	_, err := exec.LookPath("ld")
	return err == nil
}

// Build assembles the requested source with clang and links a non-PIE ELF64
// binary with ld (or gcc -no-pie -g when req.LinkLibc is true). -x assembler
// keeps .S files away from the C preprocessor, as GNU as does. The result has
// no listing: Clang cannot write one.
func (ClangBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindClang, ".s", "clang",
		[]string{"-c", "-x", "assembler", "--target=x86_64-linux-gnu", "-g"}, req)
}
