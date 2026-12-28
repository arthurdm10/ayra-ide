package lang

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// analyzeSyscallsEagerly and scanNumericConstsFields are AnalyzeSyscalls and its
// search for constants as they were before they read only what can matter.
func analyzeSyscallsEagerly(src string, flavor SyntaxFlavor, assembler string) []SyscallHint {
	if src == "" {
		return nil
	}

	rules := dialectOf(assembler, "")
	consts := scanNumericConstsFields(rules, src)
	var (
		hints    []SyscallHint
		hasRAX   bool
		raxVal   int64
		loadLine int
	)

	for ln, st := range statements(rules, src) {
		lineNum := ln.num
		line := strings.TrimSpace(st.code)
		if line == "" {
			continue
		}

		// Any label starts a new basic block, clearing tracked rax state.
		if colon := findLabelColon(line); colon >= 0 {
			hasRAX = false
			line = strings.TrimSpace(line[colon+1:])
			if line == "" {
				continue
			}
		}

		op, rest := splitFirstWord(line)
		opLower := strings.ToLower(op)
		if opLower == "" {
			continue
		}

		if opLower == "syscall" {
			if hasRAX {
				if spec, ok := LookupSyscall(int(raxVal)); ok {
					if loadLine == lineNum {
						loadLine = 0
					}
					hints = append(hints, SyscallHint{
						SyscallLine: lineNum,
						LoadLine:    loadLine,
						Spec:        spec,
					})
				}
			}
			hasRAX = false
			continue
		}

		// Control flow clobbers or merges rax state.
		if isControlFlow(opLower) {
			hasRAX = false
			continue
		}

		// Zero-operand instructions that modify rax invalidate tracking.
		switch opLower {
		case "cpuid", "rdtsc", "rdtscp":
			hasRAX = false
			continue
		}

		args := splitOperands(rest, rules)
		if len(args) == 0 {
			continue
		}

		switch opLower {
		case "xor", "xorb", "xorw", "xorl", "xorq", "sub", "subb", "subw", "subl", "subq":
			if len(args) == 2 && isRAXFamily(args[0]) && strings.EqualFold(strings.TrimSpace(args[0]), strings.TrimSpace(args[1])) {
				hasRAX = true
				raxVal = 0
				loadLine = lineNum
				continue
			}
		case "mov", "movb", "movw", "movl", "movq", "movabs", "movabsq":
			if len(args) == 2 {
				var dst, srcOp string
				if flavor == SyntaxATT || strings.HasPrefix(args[0], "$") || strings.HasPrefix(args[1], "%") {
					srcOp, dst = args[0], args[1]
				} else {
					dst, srcOp = args[0], args[1]
				}
				if isRAXFamily(dst) {
					if v, ok := parseConstOperand(srcOp, consts, flavor); ok {
						hasRAX = true
						raxVal = v
						loadLine = lineNum
					} else {
						hasRAX = false
					}
					continue
				}
			}
		}

		// Any other instruction modifying the rax family invalidates tracking.
		if writesRAX(opLower, args, flavor) {
			hasRAX = false
		}
	}

	return hints
}

func scanNumericConstsFields(rules dialect, src string) map[string]int64 {
	consts := make(map[string]int64)
	for _, st := range statements(rules, src) {
		line := strings.TrimSpace(st.code)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && strings.EqualFold(fields[1], "equ") {
			if v, ok := parseAsmInt(fields[2]); ok {
				consts[fields[0]] = v
			}
			continue
		}
		if len(fields) >= 3 && (strings.EqualFold(fields[0], ".equ") || strings.EqualFold(fields[0], ".set") || strings.EqualFold(fields[0], "%define")) {
			name := strings.TrimSuffix(fields[1], ",")
			valStr := strings.TrimSuffix(fields[2], ",")
			if v, ok := parseAsmInt(valStr); ok {
				consts[name] = v
			}
		}
	}
	return consts
}

// randomSyscallSource returns lines that load rax, define constants, end basic
// blocks and call syscall, in any order.
func randomSyscallSource(rng *rand.Rand) string {
	pick := func(from ...string) string { return from[rng.IntN(len(from))] }
	operand := func() string {
		return pick("1", "$60", "0x3c", "60", "K", "$K", "N", "$N", "rbx", "%rbx", "[rbp-8]", "'a'", "nothing")
	}
	var b strings.Builder
	for range rng.IntN(30) {
		reg := pick("rax", "%rax", "eax", "%EAX", "al", "rbx", "%rdi")
		var line string
		switch rng.IntN(12) {
		case 0, 1:
			line = fmt.Sprintf("%s %s, %s", pick("mov", "MOV", "movq", "movabs"), reg, operand())
		case 2:
			line = fmt.Sprintf("%s %s, %s", pick("mov", "movl"), operand(), reg)
		case 3:
			line = fmt.Sprintf("%s %s, %s", pick("xor", "sub", "xorl"), reg, pick(reg, "rbx"))
		case 4, 5:
			line = pick("syscall", "SYSCALL", "label: syscall", "syscall # c")
		case 6:
			name := pick("K", "N")
			line = pick(name+" equ 1", ".equ "+name+", 60", ".set "+name+", 2", "%define "+name+" 3", name+" EQU 0x3c", name+" equ", ".set "+name)
		case 7:
			line = pick("jmp x", "call f", "ret", "je x", "loop x", "x:", "x: ; y")
		case 8:
			line = pick("pop "+reg, "mul rbx", "cpuid", "rdtsc", "idiv rcx", "inc "+reg, "push "+reg, "nop", "add "+reg+", 1")
		case 9:
			line = pick("/* c", "c */", "# c", "", "mov", "mov "+reg)
		default:
			line = "mov " + reg + ", " + operand()
		}
		b.WriteString(line)
		b.WriteString(pick("\n", "\n", "\n", "; ", " \\\n", "\r\n"))
	}
	return b.String()
}

func TestAnalyzeSyscallsMatchesReadingEverything(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	hints := 0
	for range 20_000 {
		src := randomSyscallSource(rng)
		for _, asm := range []string{"gas", "nasm", ""} {
			for _, flavor := range []SyntaxFlavor{SyntaxIntel, SyntaxATT} {
				want := analyzeSyscallsEagerly(src, flavor, asm)
				require.Equal(t, want, AnalyzeSyscalls(src, flavor, asm), "%s %s %q", asm, flavor, src)
				hints += len(want)
			}
		}
	}
	assert.Greater(t, hints, 1_000, "the sources hardly reach a hint")
}

// BenchmarkAnalyzeSyscalls reads a source whose values of rax come from
// registers, memory and constants, as well as literals.
func BenchmarkAnalyzeSyscalls(b *testing.B) {
	var src strings.Builder
	src.WriteString("SYS_write equ 1\n")
	loads := []string{"mov rax, %d", "mov rax, rbx", "mov rax, [rbp-%d]", "mov rax, SYS_write", "add rbx, %d", "mov rcx, %d"}
	for i := range 50_000 {
		if i%40 == 39 {
			src.WriteString("    syscall\n")
		} else if line := loads[i%len(loads)]; strings.Contains(line, "%d") {
			fmt.Fprintf(&src, "    "+line+"\n", i%64)
		} else {
			src.WriteString("    " + line + "\n")
		}
	}
	text := src.String()
	for name, analyze := range map[string]func(string, SyntaxFlavor, string) []SyscallHint{"now": AnalyzeSyscalls, "eagerly": analyzeSyscallsEagerly} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				analyze(text, SyntaxIntel, "nasm")
			}
		})
	}
}

func TestSyscallCacheMatchesEager(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c SyscallCache
		return func(t *testing.T, src, assembler string) {
			flavor := DetectSyntaxFlavor(src, assembler)
			want := analyzeSyscallsEagerly(src, flavor, assembler)
			assertItems(t, want, AnalyzeSyscalls(src, flavor, assembler), "the whole source")
			assertItems(t, want, c.Update(src, flavor, assembler), "the changed lines")
		}
	})
}

// A line that moves takes its hint with it, though what it says is the same, and
// a constant counts wherever it is defined.
func TestSyscallCacheFollowsFarEdits(t *testing.T) {
	t.Parallel()
	var c SyscallCache
	body := "mov eax, SYS_exit\nsyscall\n"
	names := func(src string) (out []string) {
		for _, h := range c.Update(src, SyntaxIntel, "nasm") {
			out = append(out, fmt.Sprintf("%s %d %d", h.Spec.Name, h.LoadLine, h.SyscallLine))
		}
		return out
	}
	assert.Equal(t, []string{"exit 1 2"}, names(body+"SYS_exit equ 60\n"))
	assert.Equal(t, []string{"write 1 2"}, names(body+"SYS_exit equ 1\n"))
	assert.Equal(t, []string{"write 2 3"}, names("\n"+body+"SYS_exit equ 1\n"))
	assert.Equal(t, []string{"read 2 3"}, names("\n"+body+"SYS_exit equ 1\nSYS_exit equ 0\n"), "the last definition counts")
	assert.Empty(t, names("\n"+body))
}

// The two flavors can find the same facts and still read them differently.
func TestSyscallCacheFollowsFlavor(t *testing.T) {
	t.Parallel()
	var c SyscallCache
	const src = "mov 60, %eax\nsyscall\n"
	assert.Len(t, c.Update(src, SyntaxIntel, "gas"), 1, "60 is a number")
	assert.Empty(t, c.Update(src, SyntaxATT, "gas"), "60 is an address")
	assert.Len(t, c.Update(src, SyntaxIntel, "gas"), 1)
}
