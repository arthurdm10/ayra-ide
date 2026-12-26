; Lesson 4: copy and fill bytes with one instruction.
default rel

section .data
source:
    db "stack"
target:
    times 8 db '.'
again:
    times 8 db '.'

section .text
global _start

_start:
    lea rsi, [source]
    lea rdi, [target]
    mov rcx, 5
    cld                          ; @copy
    rep movsb                    ; @movsb
    mov al, '-'                  ; @copied
    mov rcx, 3
    rep stosb                    ; @stosb
    mov rcx, 0                   ; @filled
    rep stosb                    ; @stosb-again

    lea rsi, [source]            ; @compare
    lea rdi, [again]
    mov rcx, 5                   ; @count
next_byte:
    mov al, [rsi]                ; @first
    mov [rdi], al
    add rsi, 1
    add rdi, 1
    sub rcx, 1
    jne next_byte                ; @last

    mov rdi, 0                   ; @done
    mov rax, 60
    syscall
