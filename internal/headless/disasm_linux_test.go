package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/arthurdm10/ayra-ide/internal/toolchain"
)

const callProg = `.intel_syntax noprefix
.global _start
.text
_start:
    call f
    mov eax, 60
    xor edi, edi
    syscall
f:
    xor eax, eax
    ret
g:
    ud2
`

func runDisasm(t *testing.T, opts DisasmOptions) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = RunDisasm(context.Background(), opts, realDeps(), &out, &errOut)
	return code, out.String(), errOut.String()
}

func disasmJSON(t *testing.T, opts DisasmOptions) disasmReport {
	t.Helper()
	code, stdout, stderr := runDisasm(t, opts)
	var r disasmReport
	err := json.Unmarshal([]byte(stdout), &r)
	require.NoError(t, err, "exit %d: %v\n%s%s", code, err, stdout, stderr)
	require.Equal(t, 0, code, "exit %d: %v\n%s%s", code, err, stdout, stderr)
	return r
}

func texts(r disasmReport) []string {
	var out []string
	for _, in := range r.Insns {
		out = append(out, strings.Join(strings.Fields(in.Text), " "))
	}
	return out
}

func TestRunDisasmELF(t *testing.T) {
	br, err := build(context.Background(), realDeps(), toolchain.KindGAS,
		toolchain.BuildRequest{SourcePath: writeSource(t, "p.s", callProg), WorkDir: t.TempDir()})
	require.NoError(t, err)
	defer func() { _ = br.Cleanup() }()

	r := disasmJSON(t, DisasmOptions{Path: br.BinaryPath})
	require.Equal(t, 1, r.Schema, "%+v", r)
	require.Equal(t, br.BinaryPath, r.Path, "%+v", r)
	require.Equal(t, "EM_X86_64", r.Machine, "%+v", r)
	require.NotZero(t, r.Entry, "%+v", r)
	require.Equal(t, "intel", r.Syntax, "%+v", r)
	require.False(t, r.Truncated, "%+v", r)
	require.NotEmpty(t, r.Insns, "%+v", r)
	call := r.Insns[0]
	require.Equal(t, r.Entry, call.Addr, "%+v", call)
	require.Equal(t, ".text", call.Section, "%+v", call)
	require.Equal(t, "_start", call.Label, "%+v", call)
	require.Equal(t, "f", call.Symbol, "%+v", call)
	require.True(t, strings.HasPrefix(call.Bytes, "e8 "), "%+v", call)
	require.NotNil(t, call.Target, "%+v", call)
	require.Nil(t, call.Ref, "%+v", call)
	att := disasmJSON(t, DisasmOptions{Path: br.BinaryPath, Syntax: "att"})
	require.Equal(t, "att", att.Syntax)
	require.Contains(t, strings.Join(texts(att), "\n"), "%eax")
}

func TestRunDisasmSource(t *testing.T) {
	path := writeSource(t, "p.s", callProg)
	r := disasmJSON(t, DisasmOptions{Path: path})
	require.Equal(t, path, r.Path)
	require.Contains(t, texts(r), "syscall")
}

func TestRunDisasmSymbol(t *testing.T) {
	r := disasmJSON(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Symbol: "f"})
	require.Equal(t, []string{"xor eax,eax", "ret"}, texts(r))
	require.Equal(t, "f", r.Insns[0].Label)
}

func TestRunDisasmUnknownSymbol(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Symbol: "nowhere"})
	require.Equal(t, 2, code)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "nowhere")
}

func TestRunDisasmBuildError(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "b.s", "bogus\n")})
	require.Equal(t, 1, code)
	require.Empty(t, stdout)
	require.Contains(t, stderr, "bogus")
}

func TestRunDisasmText(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Format: "text"})
	require.Equal(t, 0, code)
	require.Empty(t, stderr)
	require.Contains(t, stdout, "<f>:\n")
	require.Contains(t, stdout, "syscall")
	i := strings.IndexFunc(stdout, func(r rune) bool { return r < 0x20 && r != '\t' && r != '\n' })
	require.Equal(t, -1, i, "control byte in %q", stdout)
}

// A listing past the output cap says so, and --symbol still reaches the rest.
func TestRunDisasmCap(t *testing.T) {
	// A long instruction fills the listing with fewer lines to parse than nop.
	src := writeSource(t, "big.s", ".global _start\n_start:\n.rept 400000\n movq $0x12345678, %fs:0x12345678(%rax,%rbx,8)\n.endr\nf:\n ret\n")
	// Assembling takes a second or more, so do it once and outside buildTimeout.
	path := src + ".o"
	out, err := exec.Command("as", "-o", path, src).CombinedOutput()
	require.NoError(t, err, "as: %v\n%s", err, out)
	code, _, stderr := runDisasm(t, DisasmOptions{Path: path, Format: "text"})
	require.Equal(t, 0, code)
	require.Contains(t, stderr, "ayra-ide: listing stops at 0x")
	require.Contains(t, stderr, "use --symbol")
	// With a symbol already given, that advice leads nowhere.
	code, _, stderr = runDisasm(t, DisasmOptions{Path: path, Format: "text", Symbol: "_start"})
	require.Equal(t, 0, code)
	require.Contains(t, stderr, "ayra-ide: listing stops at 0x")
	require.NotContains(t, stderr, "--symbol")
	r := disasmJSON(t, DisasmOptions{Path: path, Symbol: "f"})
	require.False(t, r.Truncated)
	require.Equal(t, []string{"ret"}, texts(r))
}

func TestRunDisasmTruncatedObjectTarget(t *testing.T) {
	src := writeSource(t, "o.s", ".text\n call elsewhere\n")
	obj := src + ".o"
	out, err := exec.Command("as", "-o", obj, src).CombinedOutput()
	require.NoError(t, err, "as: %v\n%s", err, out)
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: obj})
	require.Equal(t, 0, code, "exit %d\n%s%s", code, stdout, stderr)
	require.Contains(t, stdout, `"symbol": "elsewhere"`, "exit %d\n%s%s", code, stdout, stderr)
	require.NotContains(t, stdout, `"target"`, "exit %d\n%s%s", code, stdout, stderr)
}

func TestRunDisasmSymbolSameNameSections(t *testing.T) {
	src := writeSource(t, "o.s", ".section .text.f,\"ax\",@progbits,unique,1\nf:\n ud2\n ud2\n"+
		".section .text.f,\"ax\",@progbits,unique,2\ng:\n nop\n ret\n")
	obj := src + ".o"
	out, err := exec.Command("as", "-o", obj, src).CombinedOutput()
	require.NoError(t, err, "as: %v\n%s", err, out)
	require.Equal(t, []string{"nop", "ret"}, texts(disasmJSON(t, DisasmOptions{Path: obj, Symbol: "g"})))
}
