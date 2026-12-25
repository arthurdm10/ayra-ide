; Lesson 5: put a digit into a line of text, then print the line.
default rel

section .rodata                  ; @section
msg:
    db "3 + 4 = ?", 10
msg_len equ $ - msg              ; the number of bytes in msg

section .text
global _start

_start:
    mov rax, 3
    add rax, 4
    add rax, 48                  ; 48 is the code of the character 0
    mov [rel msg + 8], al        ; replace the question mark  @store
    ; Print msg with the write system call here.  @print
    mov rdi, 0                   ; the status to report  @exit
    mov rax, 60                  ; exit
    syscall
