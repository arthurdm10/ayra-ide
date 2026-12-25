# Lesson 4: load bytes as one number, and measure the gap inside a record.
.intel_syntax noprefix

.section .rodata
four:
    .byte 0x12, 0x34, 0x56, 0x78    # @four

.balign 8                        # start at a multiple of 8
kind:
    .byte 7                      # @kind
.balign 8
size:
    .quad 1000                   # @size

.section .text
.global _start

_start:
    mov eax, [rip + four]        # @load
    bswap eax                    # @swap
    lea rbx, [rip + kind]        # @after-swap
    lea rcx, [rip + size]
    sub rcx, rbx                 # @offset
    mov rdi, 0                   # @end
    mov rax, 60
    syscall
