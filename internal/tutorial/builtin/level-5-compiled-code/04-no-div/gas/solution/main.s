# Lesson 4: two divisions without div. One is wrong, one is missing.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov rdi, 31
    call eighth
    PRINT_DEC rax
    NEWLINE
    mov rdi, -9
    call eighth
    mov rbx, rax                 # @minus-nine
    PRINT_DEC rbx
    NEWLINE
    mov rdi, -16
    call eighth
    PRINT_DEC rax
    NEWLINE

    GET_DEC rdi                  # 0 to 4294967295
    call fives
    PRINT_DEC rax                # the quotient
    NEWLINE
    PRINT_DEC rdx                # the remainder
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# eighth(x): x / 8 as in C, where x can be negative
eighth:
    test rdi, rdi                # @eighth
    lea rax, [rdi + 7]
    cmovns rax, rdi
    sar rax, 3
    ret

# fives(x): x / 5 in rax and x % 5 in rdx, for a 32-bit number without a sign
fives:
    mov eax, edi                 # @fives
    mov edx, 0xCCCCCCCD
    imul rax, rdx
    shr rax, 34
    lea rcx, [rax + rax*4]       # 5 times the quotient
    mov edx, edi
    sub rdx, rcx
    ret
