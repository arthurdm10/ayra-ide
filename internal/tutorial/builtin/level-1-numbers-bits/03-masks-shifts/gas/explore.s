# Lesson 3: step through this file and predict single bytes, bit by bit.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov eax, 0b10110110
    and eax, 0b00001111      # @and
    mov eax, 0b10110110      # @after-and
    or eax, 0b00001111       # @or
    xor eax, 0b11111111      # @xor
    mov eax, 5               # @after-xor
    shl eax, 4               # @shl
    mov al, 0b11110000       # -16 when signed  @after-shl
    shr al, 2                # @shr
    mov al, 0b11110000       # @after-shr
    sar al, 2                # @sar
    mov rdi, 0               # @end
    mov rax, 60
    syscall
