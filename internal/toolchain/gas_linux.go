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

// GASBackend assembles and links Linux x86-64 ELF64 binaries using GNU as and ld.
type GASBackend struct{}

var _ Backend = GASBackend{}

// Kind returns KindGAS.
func (GASBackend) Kind() Kind { return KindGAS }

// Available reports whether both GNU as and ld are installed on PATH.
func (GASBackend) Available() bool {
	if _, err := exec.LookPath("as"); err != nil {
		return false
	}
	_, err := exec.LookPath("ld")
	return err == nil
}

// Build assembles req.Source with GNU as (--64 -g) and links an ELF64 binary with ld.
func (GASBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindGAS, ".s", "as", []string{"--64", "-g"}, req)
}

// NewLinuxBackends returns all Linux x86-64 toolchain backends currently
// available on PATH, checked in preferred order (GAS, then NASM).
func NewLinuxBackends() []Backend {
	candidates := []Backend{
		GASBackend{},
		NASMBackend{},
	}
	available := make([]Backend, 0, len(candidates))
	for _, b := range candidates {
		if b.Available() {
			available = append(available, b)
		}
	}
	return available
}

// buildELF64 writes req.Source into a fresh temporary directory, invokes asmBin
// directly without a shell to emit an ELF64 object file, and links it with ld.
// The temporary directory is kept intact on BuildResult so debuggers can read
// the binary and DWARF-referenced source file.
func buildELF64(
	ctx context.Context,
	kind Kind,
	ext string,
	asmBin string,
	baseAsmArgs []string,
	req BuildRequest,
) (*BuildResult, error) {
	start := time.Now()
	workDir, err := os.MkdirTemp("", "asm-ide-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	srcPath := filepath.Join(workDir, "main"+ext)
	objPath := filepath.Join(workDir, "main.o")
	binPath := filepath.Join(workDir, "main")

	if err := os.WriteFile(srcPath, []byte(req.Source), 0o600); err != nil {
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("write source: %w", err)
	}

	asmArgs := make([]string, 0, len(baseAsmArgs)+len(req.ExtraAsm)+3)
	asmArgs = append(asmArgs, baseAsmArgs...)
	asmArgs = append(asmArgs, req.ExtraAsm...)
	asmArgs = append(asmArgs, "-o", objPath, srcPath)

	asmCmd := exec.CommandContext(ctx, asmBin, asmArgs...)
	var asmOut bytes.Buffer
	asmCmd.Stdout = &asmOut
	asmCmd.Stderr = &asmOut
	if err := asmCmd.Run(); err != nil {
		_ = os.RemoveAll(workDir)
		return &BuildResult{
			Assembler: kind,
			BuildLog:  asmOut.String(),
			BuildTime: time.Since(start),
		}, fmt.Errorf("assemble failed: %w", err)
	}

	ldArgs := make([]string, 0, len(req.ExtraLink)+3)
	ldArgs = append(ldArgs, req.ExtraLink...)
	ldArgs = append(ldArgs, "-o", binPath, objPath)

	ldCmd := exec.CommandContext(ctx, "ld", ldArgs...)
	var ldOut bytes.Buffer
	ldCmd.Stdout = &ldOut
	ldCmd.Stderr = &ldOut
	if err := ldCmd.Run(); err != nil {
		_ = os.RemoveAll(workDir)
		return &BuildResult{
			Assembler: kind,
			BuildLog:  asmOut.String() + ldOut.String(),
			BuildTime: time.Since(start),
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
