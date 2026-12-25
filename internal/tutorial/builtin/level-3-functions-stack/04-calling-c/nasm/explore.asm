; Lesson 4: call a function from the C library.
default rel

section .rodata
city:
    db "Lisbon", 0

section .text
global main
extern strlen

main:
    mov rcx, rsp
    and rcx, 15                  ; rsp modulo 16  @entry
    sub rsp, 8                   ; @adjust
    lea rdi, [rel city]          ; @aligned
    call strlen                  ; @strlen
    mov rcx, rax                 ; @length
    mov eax, 0
    add rsp, 8
    ret

section .note.GNU-stack noalloc noexec nowrite progbits ; tells the linker: no code on the stack
