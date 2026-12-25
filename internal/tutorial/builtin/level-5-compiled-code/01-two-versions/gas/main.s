# Lesson 1: two C functions translated by hand. One is wrong, one is missing.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov rdi, 12
    mov rsi, 30
    call distance
    PRINT_DEC rax
    NEWLINE

    GET_DEC rdi                  # kilometres
    GET_DEC rsi                  # 0 by day, anything else at night
    call fare
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# distance(a, b): the larger number minus the smaller one
distance:
    push rbp
    mov rbp, rsp
    mov [rbp - 8], rdi           # big = a
    mov [rbp - 16], rsi          # small = b
    cmp rsi, rdi
    jle ordered
    mov [rbp - 16], rsi          # big = b  @swap
    mov [rbp - 8], rdi           # small = a
ordered:
    mov rax, [rbp - 8]
    sub rax, [rbp - 16]
    pop rbp                      # @distance-done
    ret

# fare(km, night): the price of a taxi ride in cents
fare:
    mov rax, 0                   # replace this line with your code  @fare
    ret
