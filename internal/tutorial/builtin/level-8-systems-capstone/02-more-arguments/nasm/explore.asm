; Lesson 2: a function with eight arguments that returns two values.
default rel

section .text
global main

main:
    push rbx                     ; rsp is a multiple of 16 now
    mov rdi, 10
    mov rsi, 20
    mov rdx, 30
    mov rcx, 40
    mov r8, 50
    mov r9, 60
    push 80                      ; the eighth argument
    push 70                      ; the seventh
    call totals
    mov rbx, rdx                 ; @returned
    add rsp, 16                  ; main removes what it pushed  @removed

    sub rsp, 8                   ; @pad
    push 70                      ; one argument on the stack  @one-push
    add rsp, 16

    mov eax, 0
    pop rbx
    ret

; totals(a, b, c, d, e, f, g, h): returns a + c + e + g in rax and
; b + d + f + h in rdx
totals:
    push rbp
    mov rbp, rsp
    mov rax, [rbp + 16]          ; @seventh
    add rax, rdi                 ; @seventh-loaded
    add rax, rdx
    add rax, r8
    mov rdx, [rbp + 24]
    add rdx, rsi
    add rdx, rcx
    add rdx, r9
    pop rbp
    ret                          ; @return

section .note.GNU-stack noalloc noexec nowrite progbits ; tells the linker: no code on the stack
