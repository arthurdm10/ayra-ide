# Practice: count the steps a number takes to reach 1.
.intel_syntax noprefix
.include "io64.s"            # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    GET_DEC rdi              # read a number from the input
    call collatz
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# collatz(n): signed number in rdi; the number of steps in rax, or -1 if n < 1
collatz:
    mov rax, -1              # @collatz
    cmp rdi, 1
    jl collatz_done
    mov rax, 0
next_step:
    cmp rdi, 1
    je collatz_done
    add rax, 1
    mov rcx, rdi
    and rcx, 1               # 1 if the number is odd
    cmp rcx, 0
    jne odd
    shr rdi, 1
    jmp next_step
odd:
    imul rdi, rdi, 3
    add rdi, 1
    jmp next_step
collatz_done:
    ret
