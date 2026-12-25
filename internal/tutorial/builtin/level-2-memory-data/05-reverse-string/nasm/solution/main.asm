; Practice: reverse a string in place.
default rel
%include "io64.inc"              ; PRINT_STRING and NEWLINE

section .data
answer:
    db "reversed="               ; no zero, so printing goes on into text
text:
    times 100 db 0

section .text
global _start

_start:
    call read_line               ; read a line of text from the input
    lea rdi, [rel text]
    call reverse
    PRINT_STRING answer
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; reverse(p): address of a string in rdi; reverses it in place
reverse:
    mov rsi, rdi                 ; @reverse
find_end:
    cmp byte [rsi], 0
    je end_found
    add rsi, 1
    jmp find_end
end_found:
    sub rsi, 1                   ; the last character, not the zero
swap:
    cmp rdi, rsi
    jae reversed                 ; the pointers have met
    mov al, [rdi]
    mov cl, [rsi]
    mov [rdi], cl
    mov [rsi], al
    add rdi, 1
    sub rsi, 1
    jmp swap
reversed:
    ret

; read_line: puts one line of input in text, with a zero after it.
; It asks Linux for the text with a system call. You can skip this part.
read_line:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rel text]
    mov rdx, 99
    syscall
    cmp rax, 1
    jl line_done                 ; there was no input
    cmp byte [rsi + rax - 1], 10
    jne line_done
    mov byte [rsi + rax - 1], 0
line_done:
    ret
