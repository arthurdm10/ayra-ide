# Lesson 2: loops that call a function on every pass.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .rodata
numbers:
    .quad 7, 42, 1234, 900000

.section .text
.global _start

_start:
    mov rbx, 1                   # 1 to 6 in the registers a function
    mov rbp, 2                   # has to leave as it found them
    mov r12, 3
    mov r13, 4
    mov r14, 5
    mov r15, 6

    mov rdi, 5
    call sum_squares
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + numbers]
    mov rsi, 4
    call total_digits
    PRINT_DEC rax
    NEWLINE

    PRINT_DEC rbx                # 123456 if both functions did
    PRINT_DEC rbp
    PRINT_DEC r12
    PRINT_DEC r13
    PRINT_DEC r14
    PRINT_DEC r15
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# sum_squares(n): 1*1 + 2*2 + ... + n*n in rax
sum_squares:
    push rbx                     # the total
    push r12                     # n
    push r13                     # the counter
    mov rbx, 0
    mov r12, rdi
    mov r13, 1                   # @counter
next_square:
    mov rdi, r13
    call square
    add rbx, rax                 # @after-square
    add r13, 1
    cmp r13, r12
    jle next_square
    mov rax, rbx
    pop r13
    pop r12
    pop rbx
    ret                          # @sum-done

# square(n): n*n in rax
square:
    mov rcx, rdi
    imul rcx, rdi
    mov rax, rcx
    ret

# total_digits(p, count): address of 8-byte integers in rdi, how many in rsi;
# the digits of all of them together in rax
total_digits:
    push rbx                     # @total
    push r12
    push r13
    mov rbx, rdi                 # address of the next integer
    mov r12, rsi                 # how many are left
    mov r13, 0                   # digits so far
next_number:
    cmp r12, 0
    je total_done
    mov rdi, [rbx]
    call digits
    add r13, rax
    add rbx, 8
    sub r12, 1
    jmp next_number
total_done:
    mov rax, r13
    pop r13
    pop r12
    pop rbx
    ret

# digits(n): how many digits n has, in rax. Changes rcx, rdx, rsi, rdi and
# r8 to r11, which every function is allowed to do.
digits:
    mov rax, rdi
    mov rcx, 10
    mov rsi, 0
next_digit:
    add rsi, 1
    mov rdx, 0
    div rcx
    cmp rax, 0
    jne next_digit
    mov rax, rsi
    mov rdi, 0
    mov r8, 0
    mov r9, 0
    mov r10, 0
    mov r11, 0
    ret
