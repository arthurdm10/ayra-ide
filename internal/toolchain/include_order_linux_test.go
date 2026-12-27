package toolchain_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

// TestBuildIgnoresLaunchFolder starts each assembler with Ayra launched from a
// folder that has files of the same names as the included ones.
func TestBuildIgnoresLaunchFolder(t *testing.T) {
	const (
		gasMain  = ".intel_syntax noprefix\n.include \"code.inc\"\n.include \"flag.inc\"\n.global _start\n_start:\n mov rdi, CODE+FLAG\n mov rax, 60\n syscall\n"
		nasmMain = "%include \"code.inc\"\n%include \"flag.inc\"\nglobal _start\n_start:\n mov rdi, CODE+FLAG\n mov rax, 60\n syscall\n"
	)
	tests := []struct {
		backend    toolchain.Backend
		main, text string
		equ        func(name, value string) string
		flags      []string
	}{
		{toolchain.GASBackend{}, "main.s", gasMain, gasEqu, []string{"-Iflags"}},
		{toolchain.GASBackend{}, "main.s", gasMain, gasEqu, []string{"-I", "flags"}},
		{toolchain.ClangBackend{}, "main.s", gasMain, gasEqu, []string{"-Wa,-Iflags"}},
		{toolchain.NASMBackend{}, "main.asm", nasmMain, nasmEqu, []string{"-Iflags/"}},
		{toolchain.NASMBackend{}, "main.asm", nasmMain, nasmEqu, []string{"-iflags/"}},
	}
	for _, tt := range tests {
		t.Run(string(tt.backend.Kind())+tt.flags[0], func(t *testing.T) {
			if !tt.backend.Available() {
				t.Skip("assembler not available on PATH")
			}
			launch, root := t.TempDir(), t.TempDir()
			t.Chdir(launch)
			write := func(dir, rel, text string) {
				path := filepath.Join(dir, rel)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
			}
			write(root, "src/"+tt.main, tt.text)
			write(root, "src/code.inc", tt.equ("CODE", "40"))
			write(root, "flags/flag.inc", tt.equ("FLAG", "2"))
			write(launch, "code.inc", tt.equ("CODE", "10"))

			for _, source := range []string{"", tt.text} { // on disk and unsaved
				br, err := tt.backend.Build(t.Context(), toolchain.BuildRequest{
					Source: source, SourcePath: filepath.Join(root, "src", tt.main), WorkDir: root, ExtraAsm: tt.flags,
				})
				if br != nil {
					t.Cleanup(func() { _ = br.Cleanup() })
				}
				require.NoError(t, err, "log:\n%s", buildLog(br))
				rr, err := toolchain.Run(t.Context(), br.BinaryPath, 5*time.Second)
				require.NoError(t, err)
				assert.Equal(t, 42, rr.ExitCode)
			}
		})
	}
}

// A source given by a relative path, and an include that only the launch folder
// has, are how command line users run a build.
func TestBuildFindsIncludeInLaunchFolderLast(t *testing.T) {
	backend := toolchain.GASBackend{}
	if !backend.Available() {
		t.Skip("GNU as/ld not available on PATH")
	}
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll("src", 0o755))
	require.NoError(t, os.MkdirAll("lib", 0o755))
	require.NoError(t, os.WriteFile("lib/x.inc", []byte(gasEqu("X", "1")), 0o600))
	require.NoError(t, os.WriteFile("src/main.s", []byte(".include \"lib/x.inc\"\n.global _start\n_start:\n nop\n"), 0o600))
	br, err := backend.Build(t.Context(), toolchain.BuildRequest{SourcePath: "src/main.s", WorkDir: "src"})
	if br != nil {
		t.Cleanup(func() { _ = br.Cleanup() })
	}
	require.NoError(t, err, "log:\n%s", buildLog(br))
}

func gasEqu(name, value string) string  { return ".equ " + name + ", " + value + "\n" }
func nasmEqu(name, value string) string { return name + " equ " + value + "\n" }
