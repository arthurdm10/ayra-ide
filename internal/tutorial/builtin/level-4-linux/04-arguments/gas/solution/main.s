# Lesson 4: list the arguments, then turn text into a number.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC, PRINT_STRING and NEWLINE

.section .rodata
count_label:
    .asciz "arguments: "
sum_label:
    .asciz "sum: "
typed_label:
    .asciz "typed: "

.section .bss
line:
    .space 64

.section .text
.global _start

_start:
    mov r12, [rsp]               # argc
    lea r13, [rsp + 8]           # the address of argv[0]

    mov rbx, 1                   # @start-index
    mov r14, 0                   # arguments printed
list_next:
    cmp rbx, r12
    je list_done
    mov rdi, [r13 + rbx*8]
    call print_text
    NEWLINE
    add r14, 1
    add rbx, 1
    jmp list_next
list_done:
    PRINT_STRING count_label     # @listed
    PRINT_DEC r14
    NEWLINE

    mov rdi, [r13 + 8]           # 12 + -7 + 30
    call parse
    mov rbx, rax                 # the sum
    mov rdi, [r13 + 16]
    call parse
    add rbx, rax
    mov rdi, [r13 + 24]
    call parse
    add rbx, rax
    PRINT_STRING sum_label
    PRINT_DEC rbx
    NEWLINE

    mov rax, 0                   # read one line from the input
    mov rdi, 0
    lea rsi, [rip + line]
    mov rdx, 63
    syscall
    lea rdi, [rip + line]
    call parse
    PRINT_STRING typed_label
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# parse(text): address of the text in rdi; the signed number it holds in rax
parse:
    mov rax, 0                   # @parse
    mov rsi, 0                   # 1 if there is a minus sign
    cmp byte ptr [rdi], '-'
    jne parse_next
    mov rsi, 1
    add rdi, 1
parse_next:
    movzx ecx, byte ptr [rdi]
    cmp ecx, '0'
    jb parse_end
    cmp ecx, '9'
    ja parse_end
    sub ecx, '0'
    imul rax, rax, 10
    add rax, rcx
    add rdi, 1
    jmp parse_next
parse_end:
    cmp rsi, 0
    je parse_done
    neg rax
parse_done:
    ret

# print_text(text): prints a string that ends with a zero, address in rdi
print_text:
    mov rsi, rdi
    mov rdx, 0
measure_next:
    cmp byte ptr [rsi + rdx], 0
    je measured
    add rdx, 1
    jmp measure_next
measured:
    mov rax, 1
    mov rdi, 1
    syscall
    ret
