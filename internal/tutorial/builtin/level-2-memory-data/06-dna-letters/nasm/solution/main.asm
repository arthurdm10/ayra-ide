; Practice: count the letters A, C, G and T in a string of DNA.
default rel
%include "io64.inc"              ; PRINT_DEC, PRINT_STRING and NEWLINE

section .rodata
space:
    db " ", 0

section .data
counts:                          ; four counters: A, C, G and T
    dq 99, 99, 99, 99

section .bss
text:
    resb 100

section .text
global _start

_start:
    call read_line               ; read a line of text from the input
    lea rdi, [rel text]
    lea rsi, [rel counts]
    call count_letters

    mov rbx, 0                   ; print the four counters
print_next:
    lea rcx, [rel counts]
    mov rax, [rcx + rbx*8]
    PRINT_DEC rax
    add rbx, 1
    cmp rbx, 4
    je print_done
    PRINT_STRING space
    jmp print_next
print_done:
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; count_letters(p, counts): address of a string in rdi, of four 8-byte
; counters in rsi; fills them in for A, C, G, T, or all with -1
count_letters:
    mov qword [rsi], 0           ; @count
    mov qword [rsi + 8], 0
    mov qword [rsi + 16], 0
    mov qword [rsi + 24], 0
next_letter:
    movzx eax, byte [rdi]
    add rdi, 1
    cmp al, 0
    je letters_done
    mov ecx, 0                   ; the index of the counter
    cmp al, 'A'
    je count_it
    mov ecx, 1
    cmp al, 'C'
    je count_it
    mov ecx, 2
    cmp al, 'G'
    je count_it
    mov ecx, 3
    cmp al, 'T'
    je count_it
    mov qword [rsi], -1          ; some other character
    mov qword [rsi + 8], -1
    mov qword [rsi + 16], -1
    mov qword [rsi + 24], -1
    ret
count_it:
    add qword [rsi + rcx*8], 1
    jmp next_letter
letters_done:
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
