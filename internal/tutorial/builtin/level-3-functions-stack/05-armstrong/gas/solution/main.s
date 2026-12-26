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
    push rbx                     # @armstrong
    push r12
    push r13
    push r14
    sub rsp, 8                   # keep rsp a multiple of 16 for call power
    mov rbx, rdi                 # the number
    mov r12, 0                   # how many digits it has
    mov r13, 0                   # the sum
    mov rax, rdi
    mov rcx, 10
count_digits:
    add r12, 1
    mov rdx, 0
    div rcx
    cmp rax, 0
    jne count_digits
    mov r14, rbx                 # the digits that are left
next_digit:
    mov rax, r14
    mov rcx, 10
    mov rdx, 0
    div rcx
    mov r14, rax
    mov rdi, rdx
    mov rsi, r12
    call power
    add r13, rax
    cmp r14, 0
    jne next_digit
    mov rax, 0
    cmp r13, rbx
    jne armstrong_done
    mov rax, 1
armstrong_done:
    add rsp, 8
    pop r14
    pop r13
    pop r12
    pop rbx
    ret
