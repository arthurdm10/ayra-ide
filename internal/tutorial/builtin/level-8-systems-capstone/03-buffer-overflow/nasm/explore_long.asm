; Lesson 3: thirty-two letters go into a buffer of 8 bytes.
default rel

section .data
text:
    db "AAAAAAAABBBBBBBBCCCCCCCCDDDDDDDD", 0

section .text
global _start

_start:
    lea rdi, [text]
    call keep_text
    mov rdi, 0                   ; @back
    mov rax, 60
    syscall

; keep_text(text): copies the text into 8 bytes on the stack
keep_text:
    push rbp                     ; @enter
    mov rbp, rsp
    sub rsp, 16
    mov qword [rbp - 8], 300     ; the price, a local
    mov rcx, 0                   ; @copy
next_byte:
    mov al, [rdi + rcx]
    mov [rbp + rcx - 16], al     ; @store
    add rcx, 1
    cmp al, 0
    jne next_byte
    mov rax, [rbp - 8]           ; @copied
    mov rsp, rbp                 ; @leave
    pop rbp                      ; @restore
    ret                          ; @return
