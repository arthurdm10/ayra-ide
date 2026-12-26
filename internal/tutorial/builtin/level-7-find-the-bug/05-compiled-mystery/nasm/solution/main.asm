; Lesson 5: the messages are locked with the code that mystery accepts.
;
; Each letter of a message was moved along the alphabet by the letter of the
; code at the same place: a by 0, b by 1, up to z by 25. After its last letter
; the code starts again. This program moves the letters back.
default rel

section .rodata
code:
    db "cardamom"                ; @code
code_len equ $ - code

section .bss
message:
    resb 256

section .text
global _start

_start:
    mov rax, 0                   ; read a message
    mov rdi, 0
    lea rsi, [rel message]
    mov rdx, 256
    syscall
    mov r12, rax                 ; its length
    cmp r12, 0
    jle done

    lea rsi, [rel message]
    lea rdi, [rel code]
    mov rcx, 0                   ; place in the message
    mov r8, 0                    ; place in the code
next:
    movzx eax, byte [rsi + rcx]
    cmp al, 'a'
    jb keep                      ; spaces and punctuation stay as they are
    cmp al, 'z'
    ja keep
    movzx edx, byte [rdi + r8]
    sub eax, edx                 ; letter - code letter, below 0 past a
    jns in_range
    add eax, 26
in_range:
    add eax, 'a'
    mov [rsi + rcx], al
    inc r8
    cmp r8, code_len
    jb keep
    mov r8, 0
keep:
    inc rcx
    cmp rcx, r12
    jb next

    mov rax, 1                   ; print the message
    mov rdi, 1
    mov rdx, r12
    syscall
done:
    mov rax, 60
    mov rdi, 0
    syscall
