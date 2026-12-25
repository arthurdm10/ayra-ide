# Practice: is a number the sum of its digits, each raised to a power?
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC, PRINT_STRING, NEWLINE

.section .rodata
space:
    .asciz " "

.section .text
.global _start

_start:
    GET_DEC r12                  # read a number from the input
    mov rdi, r12
    call armstrong
    PRINT_DEC r12                # print the number and the answer
    PRINT_STRING space
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# power(b, e): b multiplied by itself e times, in rax. Changes rcx and rdx,
# as a function is allowed to.
power:
    mov rax, 1
    mov rdx, rdi
    mov rcx, rsi
power_next:
    cmp rcx, 0
    je power_done
    imul rax, rdx
    sub rcx, 1
    jmp power_next
power_done:
    mov rdx, 0
    ret

# armstrong(n): number in rdi; 1 in rax if it is an Armstrong number, 0 if not
armstrong:
    mov rax, 0                   # replace this line with your code  @armstrong
    ret
