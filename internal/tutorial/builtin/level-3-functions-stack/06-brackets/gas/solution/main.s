# Practice: does every opening bracket have its closing bracket?
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .bss
text:
    .skip 200

.section .text
.global _start

_start:
    call read_line               # read a line of text from the input
    mov rbp, ')'                 # not a bracket of the text
    lea rdi, [rip + text]
    call balanced
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# balanced(p): address of a string in rdi; 1 in rax if every bracket in it
# is closed by the right one, 0 if not
balanced:
    push rbp                     # @balanced
    mov rbp, rsp                 # the stack is empty when rsp equals rbp
next_character:
    movzx eax, byte ptr [rdi]
    add rdi, 1
    cmp al, 0
    je text_ends
    mov ecx, ')'                 # the bracket that would close it
    cmp al, '('
    je opening
    mov ecx, ']'
    cmp al, '['
    je opening
    mov ecx, '}'
    cmp al, '{'
    je opening
    cmp al, ')'
    je closing
    cmp al, ']'
    je closing
    cmp al, '}'
    je closing
    jmp next_character
opening:
    push rcx
    jmp next_character
closing:
    cmp rsp, rbp
    je not_balanced              # nothing is open
    pop rcx
    cmp al, cl
    je next_character
not_balanced:
    mov rax, 0
    jmp balanced_done
text_ends:
    mov rax, 0
    cmp rsp, rbp
    jne balanced_done            # something is still open
    mov rax, 1
balanced_done:
    mov rsp, rbp
    pop rbp
    ret

# read_line: puts one line of input in text, with a zero after it.
# It asks Linux for the text with a system call. You can skip this part.
read_line:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + text]
    mov rdx, 199
    syscall
    cmp rax, 1
    jl line_done                 # there was no input
    cmp byte ptr [rsi + rax - 1], 10
    jne line_done
    mov byte ptr [rsi + rax - 1], 0
line_done:
    ret
