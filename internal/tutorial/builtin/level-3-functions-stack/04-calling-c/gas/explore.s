# Lesson 4: call a function from the C library.
.intel_syntax noprefix

.section .rodata
city:
    .asciz "Lisbon"

.section .text
.global main

main:
    mov rcx, rsp
    and rcx, 15                  # rsp modulo 16  @entry
    sub rsp, 8                   # @adjust
    lea rdi, [rip + city]        # @aligned
    call strlen                  # @strlen
    mov rcx, rax                 # @length
    mov eax, 0
    add rsp, 8
    ret

.section .note.GNU-stack,"",@progbits    # tells the linker: no code on the stack
