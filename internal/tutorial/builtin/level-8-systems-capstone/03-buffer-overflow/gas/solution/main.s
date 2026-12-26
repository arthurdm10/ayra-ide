# Lesson 3: print a name and a price from a function with a small buffer.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC, PRINT_STRING and NEWLINE

.section .rodata
costs:
    .asciz " costs "

.section .bss
line:
    .skip 65                     # 64 bytes of input and a zero

.section .text
.global _start

_start:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + line]
    mov rdx, 64
    syscall
    cmp rax, 1
    jl show
    cmp byte ptr [rsi + rax - 1], 10
    jne show
    mov byte ptr [rsi + rax - 1], 0
show:
    call fill_stack
    lea rdi, [rip + line]
    call print_ticket

    mov rdi, 0
    mov rax, 60
    syscall

# print_ticket(text): prints the name and the price
#   [rbp - 32]  name, 24 bytes
#   [rbp - 8]   price
print_ticket:
    push rbp
    mov rbp, rsp
    sub rsp, 32
    mov qword ptr [rbp - 8], 300

    mov rcx, 0                   # @copy
next_letter:
    cmp rcx, 23                  # the last byte is for the zero
    je end_name
    mov al, [rdi + rcx]
    cmp al, 0
    je end_name
    mov [rbp + rcx - 32], al
    add rcx, 1
    jmp next_letter
end_name:
    mov byte ptr [rbp + rcx - 32], 0

    mov rdx, 0                   # length of the name in the buffer
measure:
    cmp byte ptr [rbp + rdx - 32], 0
    je print_name
    add rdx, 1
    jmp measure
print_name:
    lea rsi, [rbp - 32]
    mov rdi, 1
    mov rax, 1
    syscall
    PRINT_STRING costs
    mov rax, [rbp - 8]           # @price
    PRINT_DEC rax
    NEWLINE

    mov rsp, rbp
    pop rbp
    ret                          # @return

# fill_stack: leaves dots below the stack pointer, as the calls of a larger
# program would leave other values. You can skip this function.
fill_stack:
    mov rcx, 32
    mov rax, 0x2e2e2e2e2e2e2e2e
fill_next:
    mov [rsp + rcx*8 - 264], rax
    sub rcx, 1
    jne fill_next
    ret
