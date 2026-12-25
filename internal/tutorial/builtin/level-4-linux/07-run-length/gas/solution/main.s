# Practice: write a repeated character once, with a count in front of it.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .bss
line:
    .space 256

.section .text
.global _start

_start:
    mov rax, 0                   # @encode
    mov rdi, 0
    lea rsi, [rip + line]
    mov rdx, 255                 # .bss is zero, so a zero follows the text
    syscall

    lea rbx, [rip + line]        # the character to look at
next_run:
    movzx eax, byte ptr [rbx]
    cmp al, 10                   # the newline or the zero ends the text
    je finished
    cmp al, 0
    je finished
    mov r12, 0                   # how many of them in a row
same:
    add r12, 1
    cmp [rbx + r12], al
    je same

    cmp r12, 1
    je print_character           # a single one gets no count
    PRINT_DEC r12
print_character:
    mov rax, 1
    mov rdi, 1
    mov rsi, rbx                 # the first of the run is still in memory
    mov rdx, 1
    syscall
    add rbx, r12
    jmp next_run

finished:
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall
