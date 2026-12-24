# Practice: count the 1 bits in a 32-bit number.
.intel_syntax noprefix
.include "io64.s"            # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    GET_DEC rdi              # read a number from the input
    call count_ones
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# count_ones(n): 32-bit number in edi; the number of 1 bits in rax
count_ones:
    mov rax, 0               # @ones
next_bit:
    cmp edi, 0
    je ones_done
    mov ecx, edi
    and ecx, 1               # the lowest bit, 0 or 1
    add rax, rcx
    shr edi, 1
    jmp next_bit
ones_done:
    ret
