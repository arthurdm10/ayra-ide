; Lesson 2: load one byte in five ways and predict the whole register.
default rel

section .rodata
small:
    db -5                                 ; stored as 0xfb  @data

section .text
global _start

_start:
    mov rax, 0x1111111111111111
    mov al, [rel small]                   ; @mov-al
    movzx eax, byte [rel small]           ; @movzx
    movsx rax, byte [rel small]           ; @movsx-rax
    movsx eax, byte [rel small]           ; @movsx-eax
    movsxd rax, eax                       ; @movsxd
    mov rdi, 0                            ; @end
    mov rax, 60
    syscall
