package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"asm-ide/internal/toolchain"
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
	if err := json.Unmarshal([]byte(stdout), &r); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s%s", code, err, stdout, stderr)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = br.Cleanup() }()

	r := disasmJSON(t, DisasmOptions{Path: br.BinaryPath})
	if r.Schema != 1 || r.Path != br.BinaryPath || r.Machine != "EM_X86_64" || r.Entry == 0 ||
		r.Syntax != "intel" || r.Truncated || len(r.Insns) == 0 {
		t.Fatalf("%+v", r)
	}
	call := r.Insns[0]
	if call.Addr != r.Entry || call.Section != ".text" || call.Label != "_start" || call.Symbol != "f" ||
		!strings.HasPrefix(call.Bytes, "e8 ") || call.Target == nil || call.Ref != nil {
		t.Fatalf("%+v", call)
	}
	if att := disasmJSON(t, DisasmOptions{Path: br.BinaryPath, Syntax: "att"}); att.Syntax != "att" || !strings.Contains(strings.Join(texts(att), "\n"), "%eax") {
		t.Fatalf("%+v", att)
	}
}

func TestRunDisasmSource(t *testing.T) {
	path := writeSource(t, "p.s", callProg)
	r := disasmJSON(t, DisasmOptions{Path: path})
	if r.Path != path || !slices.Contains(texts(r), "syscall") {
		t.Fatalf("%+v", r)
	}
}

func TestRunDisasmSymbol(t *testing.T) {
	r := disasmJSON(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Symbol: "f"})
	if want := []string{"xor eax,eax", "ret"}; !slices.Equal(texts(r), want) || r.Insns[0].Label != "f" {
		t.Fatalf("%q, want %q", texts(r), want)
	}
}

func TestRunDisasmUnknownSymbol(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Symbol: "nowhere"})
	if code != 2 || stdout != "" || !strings.Contains(stderr, "nowhere") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunDisasmBuildError(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "b.s", "bogus\n")})
	if code != 1 || stdout != "" || !strings.Contains(stderr, "bogus") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRunDisasmText(t *testing.T) {
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: writeSource(t, "p.s", callProg), Format: "text"})
	if code != 0 || stderr != "" || !strings.Contains(stdout, "<f>:\n") || !strings.Contains(stdout, "syscall") {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	if i := strings.IndexFunc(stdout, func(r rune) bool { return r < 0x20 && r != '\t' && r != '\n' }); i >= 0 {
		t.Fatalf("control byte %#x at %d", stdout[i], i)
	}
}

// A listing past the output cap says so, and --symbol still reaches the rest.
func TestRunDisasmCap(t *testing.T) {
	path := writeSource(t, "big.s", ".global _start\n_start:\n.skip 1<<20, 0x90\nf:\n ret\n")
	code, _, stderr := runDisasm(t, DisasmOptions{Path: path, Format: "text"})
	if code != 0 || !strings.Contains(stderr, "asm-ide: listing stops at 0x") || !strings.Contains(stderr, "use --symbol") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if r := disasmJSON(t, DisasmOptions{Path: path, Symbol: "f"}); r.Truncated || !slices.Equal(texts(r), []string{"ret"}) {
		t.Fatalf("truncated %v, %q", r.Truncated, texts(r))
	}
}

func TestRunDisasmTruncatedObjectTarget(t *testing.T) {
	src := writeSource(t, "o.s", ".text\n call elsewhere\n")
	obj := src + ".o"
	if out, err := exec.Command("as", "-o", obj, src).CombinedOutput(); err != nil {
		t.Fatalf("as: %v\n%s", err, out)
	}
	code, stdout, stderr := runDisasm(t, DisasmOptions{Path: obj})
	if code != 0 || !strings.Contains(stdout, `"symbol": "elsewhere"`) || strings.Contains(stdout, `"target"`) {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
}
