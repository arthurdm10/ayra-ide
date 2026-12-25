; Practice: does every opening bracket have its closing bracket?
default rel
%include "io64.inc"              ; PRINT_DEC and NEWLINE

section .bss
text:
    resb 200

section .text
global _start

_start:
    call read_line               ; read a line of text from the input
    mov rbp, ')'                 ; not a bracket of the text
    lea rdi, [rel text]
    call balanced
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; balanced(p): address of a string in rdi; 1 in rax if every bracket in it
; is closed by the right one, 0 if not
balanced:
    mov rax, 0                   ; replace this line with your code  @balanced
    ret

; read_line: puts one line of input in text, with a zero after it.
; It asks Linux for the text with a system call. You can skip this part.
read_line:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rel text]
    mov rdx, 199
    syscall
    cmp rax, 1
    jl line_done                 ; there was no input
    cmp byte [rsi + rax - 1], 10
    jne line_done
    mov byte [rsi + rax - 1], 0
line_done:
    ret
