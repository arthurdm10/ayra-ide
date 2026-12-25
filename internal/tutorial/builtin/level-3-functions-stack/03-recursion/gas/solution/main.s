# Lesson 3: a factorial that is wrong and a Fibonacci that is missing.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov rdi, 5
    call factorial
    mov rbx, rax                 # @factorial-done
    PRINT_DEC rbx
    NEWLINE

    mov rdi, 1
    call fib
    PRINT_DEC rax
    NEWLINE
    mov rdi, 10
    call fib
    PRINT_DEC rax
    NEWLINE
    mov rdi, 20
    call fib
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# factorial(n): 1 * 2 * ... * n in rax
factorial:
    mov rax, 1
    cmp rdi, 1
    jle factorial_end
    push rdi                     # @keep-n
    sub rdi, 1
    call factorial
    pop rdi
    imul rax, rdi                # @multiply
factorial_end:
    ret

# fib(n): fib(0) is 0, fib(1) is 1, and fib(n) is fib(n-1) + fib(n-2)
fib:
    mov rax, rdi                 # @fib
    cmp rdi, 1
    jle fib_end                  # fib(0) is 0 and fib(1) is 1
    push rdi
    sub rdi, 1
    call fib
    pop rdi
    push rax                     # keep fib(n-1)
    sub rdi, 2
    call fib
    pop rcx
    add rax, rcx
fib_end:
    ret
