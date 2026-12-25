# Lesson 3: an if without a jump, and a switch with a single one.
# GCC 16.2.1 wrote both functions with -O2. Names and comments were added,
# and the operand of the jmp is written in a form that every assembler reads.
.intel_syntax noprefix

.section .rodata
.balign 8
table:
    .quad block_c                # @table
    .quad block_d
    .quad block_e
    .quad block_a
    .quad block_b

.section .text
.global _start

_start:
    mov rdi, 70
    mov rsi, 50
    call at_most
    mov rbx, rax

    mov rdi, 2                   # code
    mov rsi, 30                  # a
    mov rdx, 12                  # b
    call pick
    mov rbx, rax                 # @pick-done

    mov rdi, 0
    mov rax, 60
    syscall

# at_most(value, limit)
at_most:
    cmp rdi, rsi
    mov rax, rsi
    cmovle rax, rdi              # @cmov
    ret                          # @cmov-done

# pick(code, a, b)
pick:
    cmp rdi, 4
    ja other_code
    jmp QWORD PTR [table + rdi*8]  # @jump
block_a:
    mov rax, rdx
    sub rax, rsi
    ret
block_b:
    mov rax, rsi
    and rax, rdx
    ret
block_c:
    mov rax, rsi
    imul rax, rdx
    ret
block_d:
    lea rax, [rsi+rdx]
    ret
block_e:
    mov rax, rsi
    sub rax, rdx
    ret
other_code:
    xor eax, eax
    ret
