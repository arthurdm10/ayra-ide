# Lesson 2: read a line, cut the newline off and measure what is left.
.intel_syntax noprefix

.section .bss
line:
    .space 16

.section .text
.global _start

_start:
    mov rax, 0                   # read
    mov rdi, 0                   # standard input
    lea rsi, [rip + line]
    mov rdx, 15                  # at most 15 bytes
    syscall                      # @typed
    mov rbx, rax                 # @read-result

    lea rsi, [rip + line]
    mov byte ptr [rsi + rbx - 1], 0
    mov rcx, 0                   # @measure
next:
    cmp byte ptr [rsi + rcx], 0
    je measured
    add rcx, 1
    jmp next
measured:
    mov rbx, rcx                 # @measured

    mov rdi, 0
    mov rax, 60
    syscall
