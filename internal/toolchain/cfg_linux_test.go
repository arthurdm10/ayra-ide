package toolchain

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cfgSrc = `.intel_syntax noprefix
.globl _start
.text
_start:
	cmp rdi, 1
	je 1f
	call f
1:
	mov eax, 60
	syscall
f:
	mov ecx, 3
2:
	dec ecx
	jnz 2b
	ret
`

func controlFlow(t *testing.T, d *Disassembly, info *ELFInfo, insn int) *CFG {
	t.Helper()
	g, err := ControlFlow(t.Context(), d, info, insn)
	require.NoError(t, err)
	return g
}

func findAddr(t *testing.T, d *Disassembly, addr uint64) int {
	t.Helper()
	i, ok := d.Find(addr, -1)
	require.True(t, ok, "no instruction at %#x", addr)
	return i
}

func TestControlFlowBuild(t *testing.T) {
	const start = "0-1 2-2 3-4[exits the program] | 0>2T 0>1N 1>2N"
	const f = "5-5 6-7 8-8[returns] | 0>1N 1>1T^ 1>2N"
	for name, tc := range map[string]struct{ exit, start, f, fAddr string }{
		"mov": {"mov eax, 60", start, f, "0x401012"},
		"push pop": {
			"push 60\n\tpop rax",
			"0-1 2-2 3-5[exits the program] | 0>2T 0>1N 1>2N",
			"6-6 7-8 9-9[returns] | 0>1N 1>1T^ 1>2N",
			"0x401010",
		},
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(cfgSrc, "mov eax, 60", tc.exit, 1)
			// ld -s leaves no symbol: f is found through the call to it.
			for wantName, path := range map[string]string{"f": buildExe(t, src), tc.fAddr: buildExe(t, src, "-s")} {
				for _, syntax := range []string{"intel", "att"} {
					d, info := disasm(t, path, DisasmOptions{Syntax: syntax}), readELF(t, path)
					checkDump(t, controlFlow(t, d, info, 0), tc.start)
					g := controlFlow(t, d, info, len(d.Insns)-1) // f's ret
					checkDump(t, g, tc.f)
					assert.Equal(t, wantName, g.Name)
				}
			}
		})
	}
}

func TestClassifyAgreesWithObjdump(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	d := disasm(t, exe, DisasmOptions{Syntax: "intel"})
	info := readELF(t, exe)
	mode := 64
	if info.Machine == "EM_386" {
		mode = 32
	}
	bad := 0
	for i := range d.Insns {
		in := &d.Insns[i]
		kind, inst := classify(in, mode)
		direct := (kind == flowCall || kind == flowBranch || kind == flowJump) && isRel(inst)
		if direct != in.HasTarget {
			assert.Fail(t, fmt.Sprintf("%#x %s %q: direct %v, HasTarget %v", in.Addr, in.Opcodes, in.Text, direct, in.HasTarget))
			if bad++; bad == 10 {
				require.FailNow(t, "too many mismatches")
			}
		}
	}
}

// buildC compiles src with gcc and returns the unstripped and stripped copies.
func buildC(t *testing.T, src string, flags ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	c, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p")
	require.NoError(t, os.WriteFile(c, []byte(src), 0o644))
	ctx := context.Background()
	out, err := exec.CommandContext(ctx, "gcc", append(flags, c, "-o", exe)...).CombinedOutput()
	require.NoError(t, err, "gcc: %v: %s", err, out)
	out, err = exec.CommandContext(ctx, "strip", "-o", exe+".stripped", exe).CombinedOutput()
	require.NoError(t, err, "strip: %v: %s", err, out)
	return exe, exe + ".stripped"
}

func requireGCC(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("gcc not available on PATH")
	}
}

func TestInferredMainGCC(t *testing.T) {
	requireGCC(t)
	const src = `#include <stdio.h>
int main(int argc, char **argv) {
	for (int i = 0; i < argc; i++)
		puts(argv[i]);
	return 0;
}
`
	for name, flags := range map[string][]string{"pie": {"-O2", "-fPIE", "-pie"}, "no pie": {"-O2", "-no-pie", "-fno-pie"}} {
		t.Run(name, func(t *testing.T) {
			exe, stripped := buildC(t, src, flags...)
			want := lookup(t, readELF(t, exe), "main").Addr
			d, info := disasm(t, stripped, DisasmOptions{}), readELF(t, stripped)
			got, ok := InferredMain(d, info)
			require.True(t, ok, "InferredMain = %#x, %v, want %#x", got, ok, want)
			require.Equal(t, want, got, "InferredMain = %#x, %v, want %#x", got, ok, want)
			assert.Equal(t, "main (inferred)", controlFlow(t, d, info, findAddr(t, d, want)).Name)
		})
	}
}

func TestControlFlowSwitchGCC(t *testing.T) {
	requireGCC(t)
	// Calls with different shapes keep gcc from turning the switch into a table
	// of values.
	const src = `#include <stdio.h>
__attribute__((noipa)) void pick(int n) {
	switch (n) {
	case 0: puts("zero"); break;
	case 1: printf("%d\n", n); break;
	case 2: putchar('2'); break;
	case 3: fputs("three", stderr); break;
	case 4: printf("%x\n", n); break;
	case 5: printf("%d %d\n", n, n); break;
	case 6: fputc('6', stderr); break;
	}
}
int main(int argc, char **argv) { pick(argc); return 0; }
`
	for name, flags := range map[string][]string{
		"pie":        {"-O2", "-fPIE", "-pie"},
		"pie cet":    {"-O2", "-fPIE", "-pie", "-fcf-protection=full"},
		"no pie":     {"-O2", "-no-pie", "-fno-pie"},
		"no pie cet": {"-O2", "-no-pie", "-fno-pie", "-fcf-protection=full"},
	} {
		t.Run(name, func(t *testing.T) {
			exe, stripped := buildC(t, src, flags...)
			pick := lookup(t, readELF(t, exe), "pick")
			d, info := disasm(t, stripped, DisasmOptions{}), readELF(t, stripped)
			entry := findAddr(t, d, pick.Addr)
			g := controlFlow(t, d, info, entry)
			cases := map[int]int{} // edges by the block they leave
			for _, e := range g.Edges {
				cases[e.From]++
			}
			assert.True(t, slices.ContainsFunc(g.Blocks, func(b CFGBlock) bool {
				i, _ := g.BlockAt(b.First)
				return cases[i] == 7
			}), "no jump to seven cases: %s", dump(g))
			for _, b := range g.Blocks {
				assert.False(t, b.Detached, "detached block at %#x: %s", d.Insns[b.First].Addr, dump(g))
				assert.NotEqual(t, exitUnknown, b.Exit, dump(g))
				got := controlFlow(t, d, info, b.Last)
				assert.Equal(t, dump(g), dump(got), "from %d", b.Last)
			}
			// Every instruction of the function but padding is in the graph.
			for i := entry; i < len(d.Insns) && d.Insns[i].Addr < pick.Addr+pick.Size; i++ {
				if _, ok := g.BlockAt(i); !ok {
					assert.Regexp(t, `nop|xchg +%ax,%ax`, d.Insns[i].Text, "%#x is not in the graph", d.Insns[i].Addr)
				}
			}
		})
	}
}

// Hand-written jumps through a table: the edges are added only when the whole
// check holds, and otherwise the cases stay detached.
func TestControlFlowSwitchTables(t *testing.T) {
	requireGCC(t)
	const (
		absolute = "cmp edi, 1\n ja out\n mov edi, edi\n jmp qword ptr [rdi*8+table]"
		relative = "cmp edi, 1\n ja out\n lea rdx, [rip+table]\n mov edi, edi\n movsxd rax, dword ptr [rdx+rdi*4]\n add rax, rdx\n jmp rax"
		abs2     = ".quad c0, c1"
		rel2     = ".long c0-table, c1-table"
	)
	for _, tc := range []struct {
		name, code, table, section string
		read                       bool
	}{
		{name: "absolute", code: absolute, table: abs2, read: true},
		{name: "relative", code: relative, table: rel2, read: true},
		{name: "narrow check", code: "cmp al, 1\n ja out\n movzx eax, al\n jmp qword ptr [rax*8+table]", table: abs2, read: true},
		{name: "copy of the index", code: "cmp edi, 1\n mov eax, edi\n ja out\n jmp qword ptr [rax*8+table]", table: abs2, read: true},
		{name: "narrow check not extended", code: "cmp al, 1\n ja out\n jmp qword ptr [rax*8+table]", table: abs2},
		{name: "no check", code: "jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "signed check", code: "cmp edi, 1\n jg out\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "index changed", code: "cmp edi, 1\n ja out\n add edi, 1\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "unfollowed instruction", code: "cmp edi, 1\n ja out\n xchg esi, edi\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "check skipped", code: "test esi, esi\n jne in\n cmp edi, 1\n ja out\nin:\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "case outside the function", code: absolute, table: ".quad c0, other"},
		{name: "case inside an instruction", code: absolute, table: ".quad c0, c1+1"},
		{name: "table past its section", code: "cmp edi, 4000\n ja out\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "huge bound", code: "cmp edi, 0x7fffffff\n ja out\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "writable table", code: absolute, table: abs2, section: ".data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := cmp.Or(tc.section, ".section .rodata")
			src := fmt.Sprintf(`.intel_syntax noprefix
.text
.globl _start
.type _start, @function
_start:
 %s
c0: mov eax, 1
 ret
c1: mov eax, 2
 ret
out: ret
.size _start, .-_start
.type other, @function
other: ret
.size other, .-other
%s
table: %s
`, tc.code, section, tc.table)
			dir := t.TempDir()
			s, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", "-nostdlib", "-static", "-no-pie", s, "-o", exe).CombinedOutput()
			require.NoError(t, err, "gcc: %s", out)
			info := readELF(t, exe)
			d := disasm(t, exe, DisasmOptions{Syntax: "intel"})
			g := controlFlow(t, d, info, findAddr(t, d, lookup(t, info, "_start").Addr))
			jmp := slices.IndexFunc(d.Insns, func(in Insn) bool { return strings.HasPrefix(in.Text, "jmp") })
			from, ok := g.BlockAt(jmp)
			require.True(t, ok, dump(g))
			var edges int
			for _, e := range g.Edges {
				if e.From == from {
					edges++
				}
			}
			if tc.read {
				assert.Equal(t, 2, edges, dump(g))
				assert.Empty(t, g.Blocks[from].Exit, dump(g))
			} else {
				assert.Zero(t, edges, dump(g))
				assert.Equal(t, exitUnknown, g.Blocks[from].Exit, dump(g))
			}
		})
	}
}
