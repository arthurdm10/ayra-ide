; Practice: in how many places do two strands of DNA differ?
default rel
%include "io64.inc"              ; PRINT_DEC and NEWLINE

section .data
align 16, db 0
    db 0
strand1:                         ; both are full of old letters
    times 112 db 'x'
strand2:
    times 112 db 'y'

section .text
global _start

_start:
    lea rdi, [rel strand1]       ; each strand is one line of input
    call read_line
    mov r12, rax
    lea rdi, [rel strand2]
    call read_line

    mov rcx, rax
    mov rdx, r12
    lea rdi, [rel strand1]
    lea rsi, [rel strand2]
    call distance
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; distance(p, q, n, m): address of the strands in rdi and rsi, their lengths
; in rdx and rcx; the number of differences in rax, or -1 if n is not m
distance:
    mov rax, 0                   ; replace this line with your code  @distance
    ret

; read_line(p): puts one line of input at the address in rdi and returns its
; length in rax, without the newline. It reads one character at a time.
read_line:
    push rbx
    push rbp
    mov rbx, rdi
    mov rbp, 0
next_char:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rbx + rbp]
    mov rdx, 1
    syscall
    cmp rax, 1
    jne end_of_line              ; there is no more input
    cmp byte [rbx + rbp], 10
    je end_of_line
    add rbp, 1
    cmp rbp, 110
    jne next_char
end_of_line:
    mov rax, rbp
    pop rbp
    pop rbx
    ret
