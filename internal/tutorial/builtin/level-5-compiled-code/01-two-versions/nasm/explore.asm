; Lesson 1: one C function, compiled twice. GCC 16.2.1 wrote both versions,
; and they are rewritten for NASM.
; The names and comments were added by hand.
default rel

section .text
global _start

_start:
    mov rdi, 7                   ; hits
    mov rsi, 4                   ; misses
    call score_O0
    mov rbx, rax

    mov rdi, 7
    mov rsi, 4
    call score_O2                ; @call-O2
    mov rbx, rax                 ; @both-done

    mov rdi, 0
    mov rax, 60
    syscall

; gcc -O0
score_O0:
    push rbp
    mov rbp, rsp
    mov qword [rbp-24], rdi
    mov qword [rbp-32], rsi
    mov rdx, qword [rbp-24]      ; @read-hits
    mov rax, rdx                 ; @hits-in-rdx
    sal rax, 2
    add rax, rdx
    add rax, rax
    mov qword [rbp-8], rax
    mov rdx, qword [rbp-32]
    mov rax, rdx
    add rax, rax
    add rax, rdx
    mov qword [rbp-16], rax
    mov rax, qword [rbp-8]
    sub rax, qword [rbp-16]
    pop rbp
    ret

; gcc -O2
score_O2:
    lea rax, [rdi+rdi*4]
    lea rdx, [rsi+rsi*2]
    add rax, rax
    sub rax, rdx
    ret
