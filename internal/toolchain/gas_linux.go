package toolchain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// Build assembles the requested source with GNU as (--64 -g) and links a
// non-PIE ELF64 binary with ld (or gcc -no-pie -g when req.LinkLibc is true).
func (GASBackend) Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	return buildELF64(ctx, KindGAS, ".s", "as", []string{"--64", "-g"}, req)
}

// NewLinuxBackends returns all Linux x86-64 toolchain backends currently
// available on PATH in preferred order. Clang comes last because it is only used
// when asked for.
func NewLinuxBackends() []Backend {
	candidates := []Backend{
		GASBackend{},
		NASMBackend{},
		ClangBackend{},
	}
	available := make([]Backend, 0, len(candidates))
	for _, b := range candidates {
		if b.Available() {
			available = append(available, b)
		}
	}
	return available
}

// buildELF64 prepares the assembly source (assembling req.SourcePath directly
// when req.Source is empty, or staging req.Source inside a fresh temporary
// directory), invokes asmBin directly without a shell to emit an ELF64 object
// file with include paths, and links it with ld or gcc -no-pie -g (LinkLibc).
// The temporary directory is removed on any error and kept intact on success
// so debuggers can read the binary and DWARF-referenced source file.
func buildELF64(
	ctx context.Context,
	kind Kind,
	ext string,
	asmBin string,
	baseAsmArgs []string,
	req BuildRequest,
) (*BuildResult, error) {
	req.SourcePath = strings.TrimSpace(req.SourcePath)
	if req.Source == "" && req.SourcePath == "" {
		return nil, errors.New("build source and source path are both empty")
	}

	if req.SourcePath != "" {
		abs, err := filepath.Abs(req.SourcePath) // the assembler runs in another folder
		if err != nil {
			return nil, fmt.Errorf("source path: %w", err)
		}
		req.SourcePath = abs
	}

	start := time.Now()
	workDir, err := os.MkdirTemp("", "ayra-ide-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	succeeded := false
	defer func() {
		if !succeeded {
			_ = os.RemoveAll(workDir)
		}
	}()

	var srcPath string
	if req.Source == "" && req.SourcePath != "" {
		srcPath = req.SourcePath
	} else {
		srcPath = filepath.Join(workDir, tempSourceName(req.SourcePath, ext))
		if err := os.WriteFile(srcPath, []byte(req.Source), 0o600); err != nil {
			return nil, fmt.Errorf("write source: %w", err)
		}
	}
	objPath := filepath.Join(workDir, "main.o")
	binPath := filepath.Join(workDir, "main")
	lstPath := filepath.Join(workDir, "main.lst")

	incDirs := resolveIncludeDirs(req)
	if bundledDir, err := materializeBundledIncludes(workDir); err == nil {
		incDirs = append(incDirs, bundledDir)
	} else {
		return nil, err
	}
	// The current directory comes last, so the folder Ayra was started in never
	// decides between two files of the same name.
	incDirs = append(incDirs, ExtraIncludeDirs(kind, req.ExtraAsm, strings.TrimSpace(req.WorkDir))...)
	incDirs = append(incDirs, ".")
	for i, dir := range incDirs {
		if incDirs[i], err = filepath.Abs(dir); err != nil {
			return nil, fmt.Errorf("include path: %w", err)
		}
	}
	var asmOut bytes.Buffer
	asmInput, expanded := srcPath, ""
	if kind == KindClang {
		asmInput, expanded, err = expandForClang(workDir, srcPath, req.Source, incDirs)
		if errors.Is(err, errExpandedTooLarge) {
			fmt.Fprintf(&asmOut, "%s:1: warning: %v; Clang reads them itself, so line numbers around them can be wrong\n", srcPath, err)
			asmInput, err = srcPath, nil
		}
		if err != nil {
			return &BuildResult{
				Assembler:  kind,
				SourcePath: srcPath,
				BuildLog:   err.Error() + "\n",
				BuildTime:  time.Since(start),
			}, fmt.Errorf("assemble failed: %w", err)
		}
	}
	includeArgs := formatIncludeArgs(kind, incDirs)
	asmArgs := make([]string, 0, len(baseAsmArgs)+len(includeArgs)+len(req.ExtraAsm)+3)
	asmArgs = append(asmArgs, baseAsmArgs...)
	asmArgs = append(asmArgs, includeArgs...)
	asmArgs = append(asmArgs, listingArgs(kind, lstPath)...)
	asmArgs = append(asmArgs, req.ExtraAsm...)
	asmArgs = append(asmArgs, "-o", objPath, asmInput)

	asmCmd := exec.CommandContext(ctx, asmBin, asmArgs...)
	// Every assembler looks in its current directory first; workDir has no
	// sources but the one being built.
	asmCmd.Dir = workDir
	asmCmd.Stdout = &asmOut
	asmCmd.Stderr = &asmOut
	asmErr := asmCmd.Run()
	asmLog := asmOut.String()
	if kind == KindClang {
		asmLog = relocateClangLog(asmLog, asmInput, expanded)
	}
	if asmErr != nil {
		if kind == KindNASM && req.Machine != "" {
			asmLog += orgHint(asmLog)
		}
		return &BuildResult{
			Assembler:  kind,
			SourcePath: srcPath,
			BuildLog:   asmLog,
			BuildTime:  time.Since(start),
		}, fmt.Errorf("assemble failed: %w", asmErr)
	}
	if kind == KindNASM {
		if err := fixNASMDebugInfo(objPath); err != nil {
			return nil, err
		}
	}

	var linkBin string
	var linkArgs []string
	if req.LinkLibc {
		gccPath, err := exec.LookPath("gcc")
		if err != nil {
			return &BuildResult{
				Assembler:  kind,
				SourcePath: srcPath,
				BuildLog:   asmLog,
				BuildTime:  time.Since(start),
			}, fmt.Errorf("link with libc requires gcc on PATH: %w", err)
		}
		linkBin = gccPath
		linkArgs = make([]string, 0, len(req.ExtraLink)+5)
		linkArgs = append(linkArgs, "-no-pie", "-g")
		linkArgs = append(linkArgs, req.ExtraLink...)
		linkArgs = append(linkArgs, "-o", binPath, objPath)
	} else {
		linkBin = "ld"
		if req.Machine != "" {
			if linkArgs, err = machineLinkArgs(req.Machine, workDir, req.ExtraLink); err != nil {
				return nil, err
			}
		}
		linkArgs = append(linkArgs, req.ExtraLink...)
		linkArgs = append(linkArgs, "-o", binPath, objPath)
	}

	ldCmd := exec.CommandContext(ctx, linkBin, linkArgs...)
	if req.Machine != "" { // a linker script of the project is named relative to it
		ldCmd.Dir = strings.TrimSpace(req.WorkDir)
	}
	var ldOut bytes.Buffer
	ldCmd.Stdout = &ldOut
	ldCmd.Stderr = &ldOut
	if err := ldCmd.Run(); err != nil {
		return &BuildResult{
			Assembler:  kind,
			SourcePath: srcPath,
			BuildLog:   asmLog + ldOut.String(),
			BuildTime:  time.Since(start),
		}, fmt.Errorf("link failed: %w", err)
	}

	var imagePath string
	if req.Machine == MachineBootSector {
		image, imageLog, err := flattenImage(ctx, workDir, binPath)
		ldOut.WriteString(imageLog)
		if err != nil {
			return &BuildResult{
				Assembler:  kind,
				SourcePath: srcPath,
				BuildLog:   asmLog + ldOut.String(),
				BuildTime:  time.Since(start),
			}, fmt.Errorf("boot image failed: %w", err)
		}
		imagePath = image
	}

	var size int64
	if st, err := os.Stat(binPath); err == nil {
		size = st.Size()
	}

	if _, err := os.Stat(lstPath); err != nil {
		lstPath = ""
	}

	succeeded = true
	return &BuildResult{
		Assembler:   kind,
		WorkDir:     workDir,
		SourcePath:  srcPath,
		BinaryPath:  binPath,
		BinarySize:  size,
		BuildLog:    asmLog + ldOut.String(),
		BuildTime:   time.Since(start),
		ListingPath: lstPath,
		ImagePath:   imagePath,
	}, nil
}

// expandForClang returns the file to give Clang: srcPath itself, or a copy in
// workDir, with its text, when it has includes to expand. src is the text of
// srcPath, or "" to read it. Line markers in the copy name the original files,
// so diagnostics and the debugger never show the copy.
func expandForClang(workDir, srcPath, src string, dirs []string) (path, expanded string, err error) {
	if src == "" {
		text, err := os.ReadFile(srcPath)
		if err != nil {
			return "", "", fmt.Errorf("read source: %w", err)
		}
		src = string(text)
	}
	out, changed, err := expandIncludes(srcPath, src, dirs)
	if err != nil || !changed {
		return srcPath, "", err
	}
	path = filepath.Join(workDir, expandedSourceName)
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		return "", "", fmt.Errorf("write expanded source: %w", err)
	}
	return path, out, nil
}

// listingArgs are the assembler flags that write a listing to path.
// --listing-lhs-width=4 and --listing-cont-lines=8 make GAS print up to 16
// bytes per row and 8 continuation rows (144 bytes per source line).
// --listing-rhs-width=200, the most it accepts, keeps long source lines apart.
// Clang has no listing option.
func listingArgs(kind Kind, path string) []string {
	switch kind {
	case KindNASM:
		return []string{"-l", path}
	case KindClang:
		return nil
	default:
		return []string{"-aln=" + path, "--listing-lhs-width=4", "--listing-cont-lines=8", "--listing-rhs-width=200"}
	}
}
