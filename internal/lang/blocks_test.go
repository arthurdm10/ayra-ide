package lang

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// editPieces are what randomEdits builds sources from: all that opens, closes,
// joins or names something across lines, and text of more than one byte a rune.
var editPieces = []string{
	"\n", "\r\n", "/*", "*/", "\\\n", "\\\r\n", "\"", "'", "`", "#", ";", "//", ":", ",", " ", "é😀", "\xff",
	"helper:", ".L1:", "1:\n", "call helper\n", "jmp helper\n", "jne .L1\n", "ret\n", "nop\n", "helper: ret; other: nop\n",
	".globl helper\n", ".align 8\n", ".type helper, @function\n", "global helper, other\n",
	".macro m\n", ".endm\n", "%macro m 0\n", "%endmacro\n", ".if 1\n", ".endif\n",
	".data\n", ".text\n", "section .bss\n", ".section .text.hot\n",
	"N equ 60\n", ".set N, 60\n", ".equ N, 1\n", "%define N 60\n",
	"mov eax, N\n", "mov $60, %eax\n", "mov $N, %eax\n", "xor eax, eax\n", "pop rax\n", "cpuid\n", "syscall\n", "mov eax, 1; syscall\n",
	".intel_syntax noprefix\n", ".att_syntax\n", ".include \"a.s\"\n", "%include 'b.s'\n",
	"# note\n", "; note\n", "nop # beside\n", "/* a\nb */\n", "mov /* a\nb */ eax, 60\n", "\n\n",
}

// randomEdits edits random sources and hands each version to check, as an editor
// would. start makes the check for one series of edits, with new caches.
func randomEdits(t *testing.T, start func() func(t *testing.T, src, assembler string)) {
	t.Helper()
	assemblers := []string{"gas", "nasm", "clang", ""}
	for seed := range uint64(200) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, 1))
			pieces := func(n int) string {
				var b strings.Builder
				for range n {
					b.WriteString(editPieces[rng.IntN(len(editPieces))])
				}
				return b.String()
			}
			check := start()
			src := pieces(rng.IntN(60))
			assembler := assemblers[rng.IntN(len(assemblers))]
			for step := range 40 {
				switch roll := rng.IntN(75); {
				case step == 0:
				case roll < 5:
					assembler = assemblers[rng.IntN(len(assemblers))]
				case roll < 8:
					src = pieces(rng.IntN(60))
				case roll < 11:
					src = ""
				default:
					// By characters, but without making others of bytes that are not UTF-8.
					var at []int
					for i := range src {
						at = append(at, i)
					}
					at = append(at, len(src))
					from := rng.IntN(len(at))
					to := min(from+rng.IntN(13), len(at)-1)
					src = src[:at[from]] + pieces(rng.IntN(3)) + src[at[to]:]
				}
				check(t, src, assembler)
				if t.Failed() {
					t.Logf("step %d, assembler %q, source %q", step, assembler, src)
					return
				}
			}
		})
	}
}

// assertItems is assert.Equal, but takes a nil slice for an empty one.
func assertItems[T any](t *testing.T, want, got []T, msg string) {
	t.Helper()
	if len(want) == 0 {
		assert.Empty(t, got, msg)
		return
	}
	assert.Equal(t, want, got, msg)
}

// readBlock is a read for blockCache.update that keeps the block itself.
func readBlock(block string) string { return block }

func TestBlocks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src, assembler string
		want                 []string
	}{
		{"empty", "", "gas", []string{""}},
		{"final line end", "a\n", "gas", []string{"a", ""}},
		{"block comment", "a /* x\ny */ b\nc", "gas", []string{"a /* x\ny */ b", "c"}},
		{"nasm continuation", "a \\\nb\nc", "nasm", []string{"a \\\nb", "c"}},
		{"nasm continuation with CRLF", "a \\\r\nb\r\nc", "nasm", []string{"a \\\r\nb\r", "c"}},
		{"gas has no continuation", "a \\\nb", "gas", []string{"a \\", "b"}},
		{"open comment", "/* open\nb\n", "gas", []string{"/* open\nb\n"}},
		{"nasm has no block comment", "/* open\nb", "nasm", []string{"/* open", "b"}},
		{"quoted marker", "\"/*\"\nb", "gas", []string{"\"/*\"", "b"}},
		{"open string", "\"open\nb", "gas", []string{"\"open", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var c blockCache[string]
			c.update(dialectOf(tc.assembler, ""), tc.src, false, readBlock)
			assert.Equal(t, tc.want, c.facts)
			lines := 0
			for _, size := range c.sizes {
				lines += size.lines
			}
			assert.Equal(t, strings.Count(tc.src, "\n")+1, lines)
		})
	}
}

// A large source is read on several goroutines.
func TestManyBlocks(t *testing.T) {
	t.Parallel()
	for _, n := range []int{parallelBlocks - 1, parallelBlocks, parallelBlocks + 1, 3*parallelBlocks + 7} {
		var want []string
		for i := range n {
			want = append(want, fmt.Sprintf("line %d é", i))
		}
		for _, end := range []string{"", "\n"} {
			src := strings.Join(want, "\n") + end
			var c blockCache[string]
			c.update(dialectGAS, "", false, readBlock)
			c.update(dialectGAS, src, false, readBlock)
			assert.True(t, slices.Equal(strings.Split(src, "\n"), c.facts), "%d lines, ending in %q", n, end)
		}
	}
}

func TestBlockUpdateReadsOnlyTheEdit(t *testing.T) {
	t.Parallel()
	lines := slices.Repeat([]string{"nop"}, 1000)
	var c blockCache[string]
	reads := 0
	read := func(block string) string {
		reads++
		return block
	}
	update := func(src string) blockChange {
		reads = 0
		return c.update(dialectGAS, src, false, read)
	}
	update(strings.Join(lines, "\n"))
	require.Equal(t, 1000, reads)

	lines[499] = "ret"
	change := update(strings.Join(lines, "\n"))
	assert.LessOrEqual(t, reads, 2, "one line changed")
	assert.Equal(t, blockChange{
		first: 499, old: 1, new: 1,
		before: blockSize{499 * 4, 499 * 4, 499},
		oldMid: blockSize{4, 4, 1}, newMid: blockSize{4, 4, 1},
	}, change)
	assert.Equal(t, []string{"nop"}, c.cut, "the facts that were replaced")

	update("ret\n" + strings.Join(lines, "\n"))
	assert.LessOrEqual(t, reads, 2, "a line inserted at the top")
	assert.Zero(t, update(c.text))
	assert.Zero(t, reads, "the same source")
}

// Facts hold parts of the block they are read from. Were those parts of the
// source, each edited line would keep the whole source of its edit in memory.
func TestBlockFactsDoNotHoldTheSource(t *testing.T) {
	t.Parallel()
	var c blockCache[string]
	c.update(dialectGAS, "a\nb\nc", false, readBlock)
	src := strings.Clone("a\nxyz\nc")
	c.update(dialectGAS, src, false, readBlock)
	require.Equal(t, []string{"a", "xyz", "c"}, c.facts)
	from := uintptr(unsafe.Pointer(unsafe.StringData(src)))
	fact := uintptr(unsafe.Pointer(unsafe.StringData(c.facts[1])))
	assert.False(t, from <= fact && fact < from+uintptr(len(src)), "the fact is a part of the source")
}

func TestBlocksMatchFresh(t *testing.T) {
	t.Parallel()
	randomEdits(t, func() func(*testing.T, string, string) {
		var c blockCache[string]
		return func(t *testing.T, src, assembler string) {
			rules := dialectOf(assembler, "")
			old := slices.Clone(c.facts)
			change := c.update(rules, src, false, readBlock)
			var fresh blockCache[string]
			fresh.update(rules, src, false, readBlock)
			assert.Equal(t, fresh.sizes, c.sizes)
			assert.Equal(t, fresh.facts, c.facts)
			assert.Equal(t, src, strings.Join(c.facts, "\n"))
			if change != (blockChange{}) {
				assert.True(t, slices.Equal(old[change.first:change.first+change.old], c.cut), "the replaced facts are %q", c.cut)
				assert.Len(t, c.facts, len(old)-change.old+change.new)
			}
		}
	})
}
