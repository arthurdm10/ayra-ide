package toolchain

import (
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
	exe, stripped := buildC(t, src, "-O2")
	pick := lookup(t, readELF(t, exe), "pick")
	d, info := disasm(t, stripped, DisasmOptions{}), readELF(t, stripped)
	entry := findAddr(t, d, pick.Addr)
	g := controlFlow(t, d, info, entry)
	var detached []CFGBlock
	for _, b := range g.Blocks {
		if strings.HasPrefix(d.Sections[d.Insns[b.First].Section], ".plt") {
			assert.Fail(t, fmt.Sprintf("block at %#x lies in the PLT: %s", d.Insns[b.First].Addr, dump(g)))
		}
		if b.Detached {
			detached = append(detached, b)
		}
	}
	require.GreaterOrEqual(t, len(detached), 7, "detached blocks, want the seven cases: %s", dump(g))
	// Every instruction of the function but padding is in the graph.
	for i := entry; i < len(d.Insns) && d.Insns[i].Addr < pick.Addr+pick.Size; i++ {
		if _, ok := g.BlockAt(i); !ok {
			assert.Contains(t, d.Insns[i].Text, "nop", "%#x is not in the graph", d.Insns[i].Addr)
		}
	}
	for _, b := range detached {
		got := controlFlow(t, d, info, b.Last)
		if assert.Equal(t, dump(g), dump(got), "from %d", b.Last) {
			assert.Equal(t, g.Name, got.Name, "from %d", b.Last)
		}
	}
	assert.True(t, slices.ContainsFunc(g.Blocks, func(b CFGBlock) bool { return b.Exit == "indirect jump: targets unknown" }), "no indirect jump: %s", dump(g))
}
