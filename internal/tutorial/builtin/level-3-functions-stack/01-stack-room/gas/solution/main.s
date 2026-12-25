# Lesson 1: two functions that keep values on the stack.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov rdi, 12
    mov rsi, 30
    call sum_of_squares
    PRINT_DEC rax
    NEWLINE

    call fill_stack
    mov rdi, 1000000
    call distinct
    PRINT_DEC rax
    NEWLINE

    call fill_stack
    mov rdi, 9876543210
    call distinct
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# sum_of_squares(a, b): a*a + b*b in rax
sum_of_squares:
    sub rsp, 16                  # @room
    imul rdi, rdi
    mov [rsp], rdi               # local 1: a*a
    imul rsi, rsi
    mov [rsp + 8], rsi           # local 2: b*b
    mov rax, [rsp]
    add rax, [rsp + 8]
    add rsp, 16
    ret                          # @sum-done

# distinct(n): number of different digits in rdi, in rax
distinct:
    sub rsp, 16                  # @distinct
    mov qword ptr [rsp], 0       # seen[0] to seen[7]
    mov qword ptr [rsp + 8], 0   # seen[8], seen[9] and 6 spare bytes
    mov rax, rdi
    mov rcx, 10
    mov rsi, 0                   # different digits so far
next_digit:
    mov rdx, 0
    div rcx                      # digit in rdx, the rest in rax
    cmp byte ptr [rsp + rdx], 0
    jne seen_before
    mov byte ptr [rsp + rdx], 1
    add rsi, 1
seen_before:
    cmp rax, 0
    jne next_digit
    mov rax, rsi
    add rsp, 16
    ret

# fill_stack: leaves other values below the stack pointer, as the calls of
# a larger program would. You can skip this function.
fill_stack:
    mov rcx, 32
fill_next:
    mov qword ptr [rsp + rcx*8 - 264], -1
    sub rcx, 1
    jne fill_next
    ret
