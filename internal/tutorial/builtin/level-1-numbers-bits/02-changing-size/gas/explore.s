# Lesson 2: load one byte in five ways and predict the whole register.
.intel_syntax noprefix

.section .rodata
small:
    .byte -5                              # stored as 0xfb  @data

.section .text
.global _start

_start:
    mov rax, 0x1111111111111111
    mov al, [rip + small]                 # @mov-al
    movzx eax, byte ptr [rip + small]     # @movzx
    movsx rax, byte ptr [rip + small]     # @movsx-rax
    movsx eax, byte ptr [rip + small]     # @movsx-eax
    movsxd rax, eax                       # @movsxd
    mov rdi, 0                            # @end
    mov rax, 60
    syscall
