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

// buildC compiles src with cc and returns the unstripped and stripped copies.
func buildC(t *testing.T, cc, src string, flags ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	c, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p")
	require.NoError(t, os.WriteFile(c, []byte(src), 0o644))
	ctx := context.Background()
	out, err := exec.CommandContext(ctx, cc, append(flags, c, "-o", exe)...).CombinedOutput()
	require.NoError(t, err, "%s: %v: %s", cc, err, out)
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

// requireGCC32 skips when gcc cannot link a 32-bit program.
func requireGCC32(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	c := filepath.Join(dir, "p.c")
	require.NoError(t, os.WriteFile(c, []byte("int main(void) { return 0; }"), 0o644))
	if out, err := exec.CommandContext(t.Context(), "gcc", "-m32", c, "-o", filepath.Join(dir, "p")).CombinedOutput(); err != nil {
		t.Skipf("gcc cannot link 32-bit programs: %s", out)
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
	for name, flags := range map[string][]string{"pie": {"-O2", "-fPIE", "-pie"}, "no pie": {"-O2", "-no-pie", "-fno-pie"}, "static": {"-O2", "-static"}, "static pie": {"-O2", "-static-pie"},
		"32-bit pie": {"-O2", "-m32", "-fPIE", "-pie"}, "32-bit pie O0": {"-O0", "-m32", "-fPIE", "-pie"},
		"32-bit no pie":             {"-O2", "-m32", "-no-pie", "-fno-pie"},
		"32-bit packed relocations": {"-O2", "-m32", "-fPIE", "-pie", "-Wl,-z,pack-relative-relocs"},
	} {
		t.Run(name, func(t *testing.T) {
			if slices.Contains(flags, "-m32") {
				requireGCC32(t)
			}
			exe, stripped := buildC(t, "gcc", src, flags...)
			want := lookup(t, readELF(t, exe), "main").Addr
			d, info := disasm(t, stripped, DisasmOptions{}), readELF(t, stripped)
			got, ok := InferredMain(d, info)
			require.True(t, ok, "InferredMain = %#x, %v, want %#x", got, ok, want)
			require.Equal(t, want, got, "InferredMain = %#x, %v, want %#x", got, ok, want)
			assert.Equal(t, "main (inferred)", controlFlow(t, d, info, findAddr(t, d, want)).Name)
		})
	}
}

func TestControlFlowSwitchCompilers(t *testing.T) {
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
	for name, cmd := range map[string][]string{
		"pie":             {"gcc", "-O2", "-fPIE", "-pie"},
		"pie cet":         {"gcc", "-O2", "-fPIE", "-pie", "-fcf-protection=full"},
		"no pie":          {"gcc", "-O2", "-no-pie", "-fno-pie"},
		"no pie cet":      {"gcc", "-O2", "-no-pie", "-fno-pie", "-fcf-protection=full"},
		"pie O0":          {"gcc", "-O0", "-fjump-tables", "-fPIE", "-pie"},
		"no pie O0":       {"gcc", "-O0", "-fjump-tables", "-no-pie", "-fno-pie"},
		"pie Os":          {"gcc", "-Os", "-fPIE", "-pie"},
		"clang pie":       {"clang", "-O2", "-fPIE", "-pie"},
		"clang no pie":    {"clang", "-O2", "-no-pie", "-fno-pie"},
		"clang pie O0":    {"clang", "-O0", "-fPIE", "-pie"},
		"clang no pie O0": {"clang", "-O0", "-no-pie", "-fno-pie"},
	} {
		t.Run(name, func(t *testing.T) {
			if cmd[0] == "clang" {
				if _, err := exec.LookPath("clang"); err != nil {
					t.Skip("clang not available on PATH")
				}
			}
			exe, stripped := buildC(t, cmd[0], src, cmd[1:]...)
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
		loop     = "next:\n movzx edi, byte ptr [rsi]\n inc rsi\n cmp edi, 1\n je next\n cmp edi, 1\n ja out\n movsxd rax, dword ptr [rdx+rdi*4]\n add rax, rdx\n jmp rax"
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
		{name: "extended before the check", code: "movzx eax, byte ptr [rsi]\n cmp al, 1\n ja out\n jmp qword ptr [rax*8+table]", table: abs2, read: true},
		{name: "flags kept past another branch", code: "movzx eax, dil\n cmp eax, 1\n je c0\n ja out\n jmp qword ptr [rax*8+table]", table: abs2, read: true},
		{name: "flags lost before the branch", code: "movzx eax, dil\n cmp eax, 1\n test esi, esi\n ja out\n jmp qword ptr [rax*8+table]", table: abs2},
		{name: "check that jumps to the switch", code: "cmp edi, 2\n jb in\n ret\nin:\n mov edi, edi\n jmp qword ptr [rdi*8+table]", table: abs2, read: true},
		{name: "check that jumps away from the switch", code: "cmp edi, 2\n jb out\n mov edi, edi\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "check of memory", code: "cmp byte ptr [rsi], 1\n ja out\n movzx eax, byte ptr [rsi]\n jmp qword ptr [rax*8+table]", table: abs2, read: true},
		{name: "checked memory written", code: "cmp byte ptr [rsi], 1\n ja out\n mov byte ptr [rdx], 9\n movzx eax, byte ptr [rsi]\n jmp qword ptr [rax*8+table]", table: abs2},
		{name: "checked memory of another address", code: "cmp byte ptr [rsi], 1\n ja out\n add rsi, 1\n movzx eax, byte ptr [rsi]\n jmp qword ptr [rax*8+table]", table: abs2},
		{name: "clang without optimization", code: "mov ecx, edi\n mov qword ptr [rsp-16], rcx\n sub edi, 1\n ja out\n mov rax, qword ptr [rsp-16]\n mov rax, qword ptr [rax*8+table]\n jmp rax", table: abs2, read: true},
		{name: "gcc without optimization", code: "cmp dword ptr [rsp-4], 1\n ja out\n mov eax, dword ptr [rsp-4]\n lea rdx, [rax*4]\n lea rax, [rip+table]\n mov eax, dword ptr [rdx+rax]\n cdqe\n lea rdx, [rip+table]\n add rax, rdx\n jmp rax", table: rel2, read: true},
		{name: "only a mask", code: "and edi, 1\n jmp qword ptr [rdi*8+table]", table: abs2},
		{name: "mask of a copy", code: "mov eax, edi\n and eax, 15\n cmp al, 1\n ja out\n and edi, 15\n jmp qword ptr [rdi*8+table]", table: abs2, read: true},
		{
			name: "bound wider than the table", table: abs2 + "\ntable2: .quad c1, c0",
			code: "test esi, esi\n jne two\n cmp edi, 3\n ja out\n jmp qword ptr [rdi*8+table]\ntwo:\n cmp edi, 1\n ja out\n jmp qword ptr [rdi*8+table2]",
		},
		{name: "table set before a loop", code: "lea rdx, [rip+table]\n" + loop, table: rel2, read: true},
		{name: "table not set on one way", code: "test esi, esi\n je in\n lea rdx, [rip+table]\nin:\n" + loop, table: rel2},
		{name: "two tables", code: "lea rdx, [rip+table]\n test esi, esi\n je in\n lea rdx, [rip+table+4]\nin:\n" + loop, table: rel2},
		{name: "table register lost in a call", code: "lea rdx, [rip+table]\n call other\n" + loop, table: rel2},
		{name: "table register kept by a call", code: "lea rbx, [rip+table]\n call other\n" + strings.ReplaceAll(loop, "rdx", "rbx"), table: rel2, read: true},
		{name: "case in the cold part", code: absolute, table: ".quad c0, cold", read: true},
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
.type _start.cold, @function
_start.cold: nop
cold: ret
.size _start.cold, .-_start.cold
%s
table: %s
`, tc.code, section, tc.table)
			dir := t.TempDir()
			s, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			for _, flags := range [][]string{{"-nostdlib", "-static", "-no-pie"}, {"-c"}} {
				out, err := exec.CommandContext(t.Context(), "gcc", append(flags, s, "-o", exe)...).CombinedOutput()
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
					assert.Equal(t, 2, edges, "%v: %s", flags, dump(g))
					assert.Empty(t, g.Blocks[from].Exit, dump(g))
				} else {
					assert.Zero(t, edges, "%v: %s", flags, dump(g))
					assert.Equal(t, exitUnknown, g.Blocks[from].Exit, dump(g))
				}
			}
		})
	}
}

func TestControlFlowSwitchTable32Bit(t *testing.T) {
	requireGCC(t)
	const src = `.intel_syntax noprefix
.globl _start
.type _start, @function
_start:
	cmp byte ptr [esi], 1
	ja out
	movzx eax, byte ptr [esi]
	jmp dword ptr [eax*4+table]
c0:	ret
	.byte 0x8d, 0x74, 0x26, 0x00 # lea esi,[esi+eiz*1+0x0]
c1:	ret
out:	ret
.size _start, .-_start
.section .rodata
table: .long c0, c1
`
	dir := t.TempDir()
	s, exe := filepath.Join(dir, "p.s"), filepath.Join(dir, "p")
	require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
	out, err := exec.CommandContext(t.Context(), "gcc", "-m32", "-nostdlib", "-static", "-no-pie", s, "-o", exe).CombinedOutput()
	require.NoError(t, err, "gcc: %s", out)
	g := controlFlow(t, disasm(t, exe, DisasmOptions{}), readELF(t, exe), 0)
	checkDump(t, g, "0-1 2-3 4-4[returns] 6-6[returns] 7-7[returns] | 0>4T 0>1N 1>2J 1>3J")
}

// In an object file, a jump from another section is known only by its relocation.
func TestControlFlowExitRelocatedJump(t *testing.T) {
	requireGCC(t)
	for _, tc := range []struct {
		target, flag string
		exits        bool
	}{
		{"local", "-m64", false},
		{"mid", "-m64", false},       // between the number and the system call, in one block
		{"_start+9", "-m64", false},  // mid, by the function's name
		{"_start+15", "-m64", false}, // the system call itself
		{"_start+5", "-m64", false},  // inside an instruction
		{"_start", "-m64", true},
		{"out", "-m64", true},
		{"far", "-m64", true},
		{"out", "-m32", false}, // the listing names no offset
	} {
		t.Run(tc.target+tc.flag, func(t *testing.T) {
			number, call := 60, "syscall"
			if tc.flag == "-m32" {
				number, call = 1, "int $0x80"
			}
			src := fmt.Sprintf(`.globl _start, far
.type _start, @function
_start:
	test %%edi, %%edi
	je out
	mov $%d, %%eax
mid:	nop
	jne quit
	nop
quit:	nop
local:	nop
	%s
out:	ret
.size _start, .-_start
far:	ret
.section .text.unlikely,"ax",@progbits
	mov $20, %%eax
	jmp %s
`, number, call, tc.target)
			dir := t.TempDir()
			s, o := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", tc.flag, "-c", s, "-o", o).CombinedOutput()
			require.NoError(t, err, "gcc: %s", out)
			d, info := disasm(t, o, DisasmOptions{}), readELF(t, o)
			g := controlFlow(t, d, info, slices.IndexFunc(d.Insns, func(in Insn) bool { return in.Label == "_start" }))
			assert.Equal(t, tc.exits, strings.Contains(dump(g), "exits the program"), dump(g))
		})
	}
}

// Object files, where a table's address and entries are relocations: the graph
// of each function has the edges of the linked one.
func TestControlFlowSwitchObjectFiles(t *testing.T) {
	requireGCC(t)
	const src = `#include <stdio.h>
void pick(int n) {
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
void each(const unsigned char *p) {
	for (; *p; p++)
		switch (*p & 31) {
		case 0: puts("zero"); break;
		case 1: printf("%d\n", *p); break;
		case 2: putchar('2'); break;
		case 3: fputs("three", stderr); break;
		case 4: printf("%x\n", *p); break;
		case 5: printf("%d %d\n", *p, *p); break;
		case 6: fputc('6', stderr); break;
		}
}
int main(int argc, char **argv) { pick(argc); each((const unsigned char *)argv[0]); return 0; }
`
	for _, cc := range []string{"gcc", "clang"} {
		for _, flags := range [][]string{
			{"-O2", "-fPIE"},
			{"-O2", "-fPIC", "-ffunction-sections"},
			{"-O2", "-fno-pie"},
			{"-O3", "-fno-pie", "-ffunction-sections"},
			{"-Os", "-fPIE"},
			{"-O0", "-fjump-tables", "-fPIE"},
			{"-O0", "-fjump-tables", "-fno-pie"},
		} {
			if cc == "clang" {
				flags = slices.DeleteFunc(flags, func(f string) bool { return f == "-fjump-tables" })
			}
			t.Run(cc+" "+strings.Join(flags, " "), func(t *testing.T) {
				if _, err := exec.LookPath(cc); err != nil {
					t.Skip(cc + " not available on PATH")
				}
				dir := t.TempDir()
				c, o, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
				require.NoError(t, os.WriteFile(c, []byte(src), 0o644))
				out, err := exec.CommandContext(t.Context(), cc, append(slices.Clone(flags), "-c", c, "-o", o)...).CombinedOutput()
				require.NoError(t, err, "%s", out)
				out, err = exec.CommandContext(t.Context(), cc, "-no-pie", o, "-o", exe).CombinedOutput()
				require.NoError(t, err, "%s", out)
				for _, name := range []string{"pick", "each"} {
					want := switchEdges(t, exe, name)
					require.NotEmpty(t, want, "%s: no table in the linked program", name)
					assert.Equal(t, want, switchEdges(t, o, name), name)
				}
			})
		}
	}
}

// gcc -O2 moves a case that ends in a cold call to <name>.cold, which in an
// object file is in another section.
func TestControlFlowSwitchObjectColdCase(t *testing.T) {
	requireGCC(t)
	const src = `#include <stdio.h>
#include <stdlib.h>
__attribute__((cold, noinline)) void die(int n) { fprintf(stderr, "%d", n); abort(); }
void pick(int n) {
	switch (n) {
	case 0: puts("zero"); break;
	case 1: printf("%d\n", n); break;
	case 2: putchar('2'); break;
	case 3: die(n); break;
	case 4: printf("%x\n", n); break;
	case 5: printf("%d %d\n", n, n); break;
	case 6: fputc('6', stderr); break;
	}
	putchar('.');
}
int main(int argc, char **argv) { pick(argc); return 0; }
`
	for _, flags := range [][]string{{"-O2", "-fPIE"}, {"-O2", "-fno-pie"}, {"-O2", "-ffunction-sections"}} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			dir := t.TempDir()
			c, o, exe := filepath.Join(dir, "p.c"), filepath.Join(dir, "p.o"), filepath.Join(dir, "p")
			require.NoError(t, os.WriteFile(c, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", append(slices.Clone(flags), "-c", c, "-o", o)...).CombinedOutput()
			require.NoError(t, err, "%s", out)
			out, err = exec.CommandContext(t.Context(), "gcc", "-no-pie", o, "-o", exe).CombinedOutput()
			require.NoError(t, err, "%s", out)
			info := readELF(t, o)
			require.True(t, slices.ContainsFunc(info.Symbols, func(s ELFSymbol) bool { return s.Name == "pick.cold" }), "gcc made no pick.cold")
			want := switchEdges(t, exe, "pick")
			require.Len(t, want, 6, "six of the seven cases stay in pick")
			assert.Equal(t, want, switchEdges(t, o, "pick"))
		})
	}
}

// The .cold case gets no edge, whether or not its section is in the listing, and
// any other place in another section leaves the table unread.
func TestControlFlowSwitchObjectColdEntry(t *testing.T) {
	requireGCC(t)
	const (
		read    = "0-1 2-3[continues in _start.cold] 4-5[returns] 6-7[returns] 8-8[returns] | 0>4T 0>1N 1>2J 1>3J"
		symbols = ".type _start.cold, @function\n_start.cold: nop\n cold: ret\n.size _start.cold, .-_start.cold\n"
	)
	for _, tc := range []struct {
		name, entry, cold string
		read              bool
	}{
		{name: "start of the cold part", entry: "_start.cold", cold: symbols, read: true},
		{name: "inside the cold part", entry: "cold", cold: symbols, read: true},
		{name: "before the cold part", entry: "before", cold: "before: ret\n" + symbols},
		{name: "past the cold part", entry: "past", cold: symbols + "past: ret\n"},
		{name: "another function's cold part", entry: "f.cold", cold: ".type f.cold, @function\nf.cold: ret\n.size f.cold, .-f.cold\n"},
		{name: "cold label that is no function", entry: "_start.cold", cold: "_start.cold: ret\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`.intel_syntax noprefix
.text
.globl _start
.type _start, @function
_start:
 cmp edi, 2
 ja out
 mov edi, edi
 jmp qword ptr [rdi*8+table]
c0: mov eax, 1
 ret
c1: mov eax, 2
 ret
out: ret
.size _start, .-_start
.section .text.unlikely,"ax",@progbits
%s
.section .rodata
table: .quad c0, c1, %s
`, tc.cold, tc.entry)
			dir := t.TempDir()
			s, o := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", "-c", s, "-o", o).CombinedOutput()
			require.NoError(t, err, "gcc: %s", out)
			info := readELF(t, o)
			for _, opts := range []DisasmOptions{{}, {Section: ".text"}} {
				g := controlFlow(t, disasm(t, o, opts), info, 0)
				if tc.read {
					checkDump(t, g, read)
				} else {
					assert.Contains(t, dump(g), exitUnknown, "%+v", opts)
					assert.Len(t, g.Edges, 2, dump(g))
				}
			}
		})
	}
}

// The .cold part jumps back with another system call number, which a listing of
// .text does not show: the number set before the switch must not reach it.
func TestControlFlowSwitchObjectColdReturns(t *testing.T) {
	requireGCC(t)
	const src = `.intel_syntax noprefix
.text
.globl _start
.type _start, @function
_start:
 mov eax, 60
 cmp edi, 1
 ja out
 mov edi, edi
 jmp qword ptr [rdi*8+table]
c0: jmp sys
out: jmp sys
sys: syscall
 ret
.size _start, .-_start
.section .text.unlikely,"ax",@progbits
.type _start.cold, @function
_start.cold: mov eax, 1
 jmp sys
.size _start.cold, .-_start.cold
.section .rodata
table: .quad c0, _start.cold
`
	dir := t.TempDir()
	s, o := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
	require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
	out, err := exec.CommandContext(t.Context(), "gcc", "-c", s, "-o", o).CombinedOutput()
	require.NoError(t, err, "gcc: %s", out)
	g := controlFlow(t, disasm(t, o, DisasmOptions{Section: ".text"}), readELF(t, o), 0)
	assert.Contains(t, dump(g), "continues in _start.cold")
	assert.NotContains(t, dump(g), "exits the program")
}

// switchEdges lists the edges of the blocks with more than two of them, as
// offsets in the function called name.
func switchEdges(t *testing.T, path, name string) []string {
	t.Helper()
	d, info := disasm(t, path, DisasmOptions{Syntax: "intel"}), readELF(t, path)
	fn := lookup(t, info, name)
	i := slices.IndexFunc(d.Insns, func(in Insn) bool {
		return in.Addr == fn.Addr && (info.Type != "REL" || d.Header(in.Section) == fn.Index)
	})
	require.GreaterOrEqual(t, i, 0)
	g := controlFlow(t, d, info, i)
	out := map[int][]string{}
	for _, e := range g.Edges {
		out[e.From] = append(out[e.From], fmt.Sprintf("%#x>%#x", d.Insns[g.Blocks[e.From].Last].Addr-fn.Addr, d.Insns[g.Blocks[e.To].First].Addr-fn.Addr))
	}
	var edges []string
	for _, list := range out {
		if len(list) > 2 {
			edges = append(edges, list...)
		}
	}
	slices.Sort(edges)
	return edges
}

// What only an object file can leave open: the table stays unread.
func TestControlFlowSwitchObjectRefused(t *testing.T) {
	requireGCC(t)
	const jump = "cmp edi, 1\n ja out\n mov edi, edi\n jmp qword ptr [rdi*8+table]"
	for _, tc := range []struct {
		name, code, table, more string
		read                    bool
	}{
		{name: "all relocated", code: jump, table: ".quad c0, c1", read: true},
		// The other section's addresses start over, below the end of the function.
		{name: "another section names a part of the table", code: jump, table: ".quad c0, c1", more: ".section .text.b,\"ax\"\n lea rax, [rip+table+8]", read: true},
		{name: "entry without a relocation", code: jump, table: ".quad c0, 5"},
		{name: "entry of an undefined symbol", code: jump, table: ".quad c0, elsewhere"},
		{name: "entry of a weak symbol", code: jump, table: ".quad c0, maybe", more: ".weak maybe\n.set maybe, c1"},
		{name: "entry in another section", code: jump, table: ".quad c0, table"},
		{name: "entry of another type", code: jump, table: ".quad c0\n .long c1, 0"},
		{name: "bound left to the linker", code: "cmp edi, offset flat:limit\n ja out\n jmp qword ptr [rdi*8+table]", table: ".quad c0, c1"},
		{name: "checked memory of another symbol", code: "cmp byte ptr [rsi+one], 1\n ja out\n movzx eax, byte ptr [rsi+two]\n jmp qword ptr [rax*8+table]", table: ".quad c0, c1"},
		{name: "jumped into from another section", code: "cmp edi, 1\n ja out\nin:\n jmp qword ptr [rdi*8+table]", table: ".quad c0, c1", more: ".section .text.unlikely,\"ax\"\n jmp in"},
		{name: "address taken in another section", code: "cmp edi, 1\n ja out\nin:\n jmp qword ptr [rdi*8+table]", table: ".quad c0, c1", more: ".section .text.unlikely,\"ax\"\n lea rax, [rip+in]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
%s
.section .rodata
table: %s
`, tc.code, tc.more, tc.table)
			dir := t.TempDir()
			s, o := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", "-c", s, "-o", o).CombinedOutput()
			require.NoError(t, err, "gcc: %s", out)
			info := readELF(t, o)
			d := disasm(t, o, DisasmOptions{Syntax: "intel"})
			start := lookup(t, info, "_start")
			entry := slices.IndexFunc(d.Insns, func(in Insn) bool { return in.Addr == start.Addr && d.Header(in.Section) == start.Index })
			require.GreaterOrEqual(t, entry, 0)
			g := controlFlow(t, d, info, entry)
			indirect := slices.ContainsFunc(g.Blocks, func(b CFGBlock) bool { return b.Exit == exitUnknown })
			assert.Equal(t, !tc.read, indirect, dump(g))
		})
	}
}

// In an object file a relocation may be all that says an address is taken.
func TestControlFlowExitRelocatedAddress(t *testing.T) {
	requireGCC(t)
	for name, take := range map[string]string{
		"lea":     "lea mid(%rip), %rax",
		"mov":     "mov $mid, %edi",
		"movabs":  "movabs $mid, %rax",
		"store":   "movq $mid, var(%rip)",
		"nothing": "nop",
	} {
		t.Run(name, func(t *testing.T) {
			src := fmt.Sprintf(`.globl _start
.type _start, @function
_start:
	mov $60, %%eax
mid:	syscall
	ret
.size _start, .-_start
.section .text.unlikely,"ax",@progbits
	%s
.data
var:	.quad 0
`, take)
			dir := t.TempDir()
			s, o := filepath.Join(dir, "p.s"), filepath.Join(dir, "p.o")
			require.NoError(t, os.WriteFile(s, []byte(src), 0o644))
			out, err := exec.CommandContext(t.Context(), "gcc", "-c", s, "-o", o).CombinedOutput()
			require.NoError(t, err, "gcc: %s", out)
			d, info := disasm(t, o, DisasmOptions{}), readELF(t, o)
			g := controlFlow(t, d, info, slices.IndexFunc(d.Insns, func(in Insn) bool { return in.Label == "_start" }))
			assert.Equal(t, take == "nop", strings.Contains(dump(g), "exits the program"), dump(g))
		})
	}
}
