package lang

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func wideLoadsFor(assembler, src string) (out []Mistake) {
	idx := BuildWorkspaceIndex(map[string]string{"a": src}, []string{"a"}, assembler)
	for _, m := range idx.BeginnerMistakes("a") {
		if m.Message != pastEndMistakeMsg {
			out = append(out, m)
		}
	}
	return out
}

func TestWideLoadMessage(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []Mistake{{Line: 4, Col: 5, Message: "This reads 8 bytes, but `b` is 1 byte long, so the rest comes from whatever follows it; read it as `byte` with `movzx`, or `movsx` if it is signed."}},
		wideLoadsFor("nasm", "section .data\nb db 1\nsection .text\n    mov rax, [b]\n ret\n"))
	assert.Equal(t, []Mistake{{Line: 5, Col: 2, Message: "This reads 4 bytes, but `b` is 2 bytes long, so the rest comes from whatever follows it; read it as `word ptr` with `movzx`, or `movsx` if it is signed."}},
		wideLoadsFor("gas", ".intel_syntax noprefix\n.data\nb: .word 1\n.text\n mov eax, b\n ret\n"))
	assert.Equal(t, []Mistake{{Line: 4, Col: 2, Message: "This reads 4 bytes, but `b` is 2 bytes long, so the rest comes from whatever follows it; read it with `movzwl`, or `movswl` if it is signed."}},
		wideLoadsFor("gas", ".data\nb: .word 1\n.text\n movl b, %eax\n ret\n"))
	assert.Equal(t, []Mistake{{Line: 4, Col: 2, Message: "This reads 8 bytes, but `b` is 4 bytes long, so the rest comes from whatever follows it; read it into a 32-bit register, or with `movsxd` if it is signed."}},
		wideLoadsFor("nasm", "section .data\nb dd 1\nsection .text\n mov rax, [b]\n ret\n"))
	assert.Equal(t, []Mistake{{Line: 4, Col: 2, Message: "This reads 8 bytes, but `b` is 4 bytes long, so the rest comes from whatever follows it; read it into a 32-bit register, or with `movslq` if it is signed."}},
		wideLoadsFor("clang", ".data\nb: .long 1\n.text\n movq b(%rip), %rax\n ret\n"))
}

// The meaning of each form was checked against the code that NASM, GAS and Clang
// make of it.
func TestWideLoadForms(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, assembler, data string // with a label b of one byte
		wide, silent          []string
	}{
		{
			"NASM", "nasm", "section .data\nb db 1\nsection .text\n",
			[]string{
				"mov rax, [b]", "mov eax, [b]", "mov ax, [b]", "MOV RAX, [ b ]", "mov rax, [rel b]", "mov rax, [abs b]", "mov rax, qword [b]",
				"mov rax, qword[b]", "mov r9d, [$b]", "movzx eax, word [b]", "movsx rax, dword [b]", "movsxd rax, [b]", "movsxd rax, dword [b]",
			},
			[]string{
				"mov rax, b", "mov al, [b]", "mov ah, [b]", "movzx eax, byte [b]", "movsx rax, byte [b]", "lea rax, [b]", "mov [b], rax",
				"mov rax, [b+1]", "mov rax, [b-7]", "mov rax, [b+rcx]", "mov rax, [b+rcx*8]", "mov rax, [rel b+0]", "mov rax, [fs:b]", "mov rax, [B]",
				"mov rax, [rel b wrt ..plt]", "mov rax, [c]", "mov rax, 'b'", "mov rax, \"[b]\"", "mov ds, [b]", "movq xmm0, [b]", "mov qword [b], 1", "mov rax",
			},
		},
		{
			"GAS Intel", "gas", ".intel_syntax noprefix\n.data\nb: .byte 1\n.text\n",
			[]string{
				"mov rax, b", "mov rax, [b]", "mov rax, [rip+b]", "mov rax, [ RIP + b ]", "mov rax, [b+rip]", "mov rax, b[rip]", "mov rax, QWORD PTR b",
				"mov rax, qword ptr [rip+b]", "mov rax, qword ptr b[rip]", "mov rax, qword ptr[b]", "mov rax, qword [b]", "movabs rax, b",
				"movzx eax, word ptr b", "movzx eax, WORD PTR [b]", "movsxd rax, b", "movsxd rax, dword ptr b",
			},
			[]string{
				"mov rax, OFFSET b", "mov rax, offset flat:b", "mov al, b", "movzx eax, byte ptr b", "movzx eax, byte ptr [b]", "lea rax, b", "lea rax, [rip+b]",
				"mov b, rax", "mov qword ptr b, rax", "mov rax, b+1", "mov rax, b[rcx]", "mov rax, [rcx+b]", "mov rax, [rip+b+1]", "mov rax, fs:b",
				"mov rax, b@GOTPCREL[rip]", "mov rax, [rip+b@GOTPCREL]", "movq xmm0, b", "mov rax, c",
			},
		},
		{
			"AT&T", "gas", ".data\nb: .byte 1\n.text\n",
			[]string{
				"mov b, %rax", "movq b, %rax", "movl b, %eax", "movw b, %ax", "movq b(%rip), %rax", "MOVQ b (%RIP), %RAX", "movabs b, %rax", "movabsq b, %rax",
				"movzwl b, %eax", "movzwq b(%rip), %rax", "movswl b, %eax", "movswq b, %rax", "movslq b, %rax", "movsl b, %rax", "movsxd b, %rax",
			},
			[]string{
				"movq $b, %rax", "movb b, %al", "movzbl b, %eax", "movsbq b(%rip), %rax", "movzx b, %eax", "leaq b, %rax", "leaq b(%rip), %rax",
				"movq %rax, b", "movq %rax, b(%rip)", "movq b+1, %rax", "movq b(%rcx), %rax", "movq b(,%rcx,8), %rax", "movq %fs:b, %rax",
				"movq b@GOTPCREL(%rip), %rax", "movq b, %xmm0", "movq c, %rax", "mov b, %ds",
			},
		},
	} {
		for _, insn := range tt.wide {
			assert.Len(t, wideLoadsFor(tt.assembler, tt.data+" "+insn+"\n"), 1, "%s: %s", tt.name, insn)
			assert.Empty(t, wideLoadsFor(tt.assembler, tt.data+"%macro m 0\n "+insn+"\n%endmacro\n.macro m\n"+insn+"\n.endm\n"), "%s: %s in a macro", tt.name, insn)
			assert.Empty(t, wideLoadsFor(tt.assembler, tt.data+"%if 1\n .if 1\n "+insn+"\n"), "%s: %s in a condition", tt.name, insn)
		}
		for _, insn := range tt.silent {
			assert.Empty(t, wideLoadsFor(tt.assembler, tt.data+" "+insn+"\n"), "%s: %s", tt.name, insn)
		}
	}
	// Each of these is read by the rules of its own syntax, or not at all.
	assert.Empty(t, wideLoadsFor("gas", ".data\nb: .byte 1\n.text\n movq %rax, b\n.intel_syntax noprefix\n ret\n"), "AT&T store before a switch to Intel")
	assert.Empty(t, wideLoadsFor("gas", ".intel_syntax noprefix\n.data\nb: .byte 1\n.text\n mov b, rax\n.att_syntax\n ret\n"), "Intel store before a switch to AT&T")
}

func TestWideLoadData(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		assembler string
		load      string
		wide      []string
		silent    []string
	}{
		{
			"nasm", "\nsection .text\n mov rax, [b]\n",
			[]string{
				"section .data\nb: db 1", "section .data\nb:\n db 1", "section .data\nb db 1\nc db 2", "section .data\nb DW 1", "section .data\nb dd 1.5",
				"section .data\nb db 'A'\ntext db 'BC'", "section .data\nb db ?", "section .data\nb db 2 + 3", "section .data\nb db 1 ; , 2",
				"section .data\nb db 1\ntext times 8 db 0", "section .data\nb db 1\nn equ $ - b", "section .bss\nb resb 1\nbuf resb 64", "section .bss\nb: resd 1",
				"section .bss\nb resb 0x1", "section .rodata\nglobal b\nb db 1\n", "section .data\nb db 1\nsection .bss\nx resb 1\nsection .data\nc db 2",
				"%macro m 0\n%endmacro\nsection .data\nb db 1",
				"section .data\nb db 1\nsection .text\n m rax",
			},
			[]string{
				"section .data\nb dq 1", "section .data\nb dt 1.0", "section .data\nb db 1, 2", "section .data\nb db 1\n db 2", "section .data\nb: db 1\n times 7 db 0",
				"section .data\nb times 8 db 0", "section .data\nb: times 8 db 0", "section .data\nb db 'text'", "section .data\nb db \"A\", 0", "section .data\nb db `\\n`",
				"section .data\nb db 8 dup (0)", "section .data\nb db 8 DUP (0)", "section .bss\nb resb 8", "section .bss\nb resb SIZE", "section .bss\nb resw 4", "section .data\nb db 1\nalign 8",
				"section .data\nb db 1\n%include \"rest.inc\"", "section .data\nb db 1\n more_data", "section .data\nb:\n more_data\n db 1",
				"section .data\nb db 1\nsection .bss\nx resb 1\nsection .data\n db 2", "section .data\nb db 1\n%ifdef A\n db 2\n%endif",
				"section .data\n%ifdef A\nb db 1\n%else\nb dq 1\n%endif", "section .data\nb db 1\n%ifdef A\nc db 2\n%endif\n db 3",
				"%define LIST 1, 2, 3, 4, 5, 6, 7, 8\nsection .data\nb db LIST", "section .data\nb db 1\n%define b rsp", "extern b", "b equ 5", "section .data\nb db 1\nb db 2",
				"section .data\n%rep 8\nb db 1\n%endrep", "struc s\nb: resb 1\nendstruc", "section .data\nb db 1\n[section .data]\n db 2", "absolute 0\nb resb 1",
				"section .data\nf:\n.b db 1", "section .data\nb: db",
			},
		},
		{
			"gas", "\n.text\n mov b, %rax\n",
			[]string{
				".data\nb: .byte 1", ".data\nb:\n .byte 1", ".data\nb: .short 1\nc: .short 2", ".data\nb: .int 1", ".data\nb: .long 1\nlen = . - b", ".data\nb: .long 1\n.equ len, . - b",
				".data\n.globl b\n.type b, @object\nb: .long 1\n.size b, 4", ".data\nb: .byte 'A'", ".data\nb: .byte 'A", ".data\nb: .byte '\\n'", ".bss\nb: .skip 1", ".bss\nb: .zero 4\nbuf: .zero 64",
				".section .data,\"aw\"\nb: .byte 1", ".data\nb: .float 1.5", ".data; b: .byte 1; c: .byte 2",
			},
			[]string{
				".data\nb: .quad 1", ".data\nb: .double 1", ".data\nb: .byte 1, 2", ".data\nb: .byte 1\n .byte 2", ".data\nb: .ascii \"A\"", ".data\nb: .asciz \"A\"", ".data\nb: .string \"\"",
				".bss\nb: .skip 8", ".bss\nb: .skip 3", ".bss\nb: .skip SIZE", ".bss\nb: .space 64", ".data\nb: .byte 1\n .balign 8", ".data\nb: .byte 1\n. = . + 7", ".data\nb: .byte 1\n.org 8", ".data\nb: .fill 8, 1, 0", ".data\nb: .fill 1", ".comm b, 1",
				".data\n.rept 8\nb: .byte 1\n.endr", ".data\nb: .byte 1\n.rept 7\n .byte 0\n.endr", ".data\nb: .byte 1\n.text\n.pushsection .data\n .byte 2\n.popsection",
				".section .data,\"aw\"\nb: .byte 1\n.text\n.data\n .byte 2", ".extern b", ".data\n1: .byte 1", ".data\nb: .byte",
			},
		},
	} {
		for _, data := range tt.wide {
			assert.Len(t, wideLoadsFor(tt.assembler, data+tt.load), 1, "%s: %s", tt.assembler, data)
			assert.Len(t, wideLoadsFor(tt.assembler, tt.load+data+"\n"), 1, "%s: load before %s", tt.assembler, data)
		}
		for _, data := range tt.silent {
			assert.Empty(t, wideLoadsFor(tt.assembler, data+tt.load), "%s: %s", tt.assembler, data)
		}
	}
	require.Empty(t, wideLoadsFor("nasm", "b: db 1\n nop\n mov rax, [b]\n"), "code follows the item")
}

// Lower case can take more bytes than what was typed.
func TestWideLoadWordsThatGrowInLowerCase(t *testing.T) {
	for _, assembler := range []string{"gas", "nasm"} {
		for _, stmt := range []string{"\u023a", ".\u023a", "%\u023a", "\xe9", "\u023a db 1", "x \u023a"} {
			assert.NotPanics(t, func() { wideLoadsFor(assembler, stmt+"\n") }, "%s: %q", assembler, stmt)
		}
	}
	assert.Len(t, wideLoadsFor("nasm", "section .data\n\u023a\u023a db 1\nn db 1\nsection .text\nmov rax, [n]\n"), 1)
}
