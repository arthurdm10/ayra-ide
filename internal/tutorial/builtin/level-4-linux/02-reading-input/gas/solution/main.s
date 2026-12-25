# Lesson 2: copy the input to the output and count its lines.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC, PRINT_STRING and NEWLINE

.section .rodata
lines_label:
    .asciz "lines: "

.section .data
buffer:
    .fill 64, 1, '.'             # 64 dots, so that you can see what is written

.section .text
.global _start

_start:
    call copy
    PRINT_STRING lines_label
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# copy: copies standard input to standard output and returns the number of
# lines in rax
copy:
    push rbx                     # room for a count that survives a syscall
    mov rbx, 0

next_piece:
    mov rax, 0                   # @copy
    mov rdi, 0
    lea rsi, [rip + buffer]
    mov rdx, 64
    syscall
    cmp rax, 0
    jle copy_done                # 0: end of the input, below 0: an error

    mov rcx, 0
next_byte:
    cmp byte ptr [rsi + rcx], 10
    jne not_newline
    add rbx, 1
not_newline:
    add rcx, 1
    cmp rcx, rax
    jne next_byte

    mov rdx, rax                 # @how-many
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + buffer]
    syscall                      # @echo
    jmp next_piece

copy_done:
    mov rax, rbx
    pop rbx
    ret
