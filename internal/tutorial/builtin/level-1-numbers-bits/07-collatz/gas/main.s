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
    mov rax, 0               # replace this line with your code  @collatz
    ret
