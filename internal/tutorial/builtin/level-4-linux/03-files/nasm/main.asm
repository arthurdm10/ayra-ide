; Lesson 3: print a file.
default rel
%include "io64.inc"              ; PRINT_DEC, PRINT_STRING and NEWLINE

section .rodata
path:
    db "timetabel.txt", 0        ; @path
no_such_path:
    db "winter.txt", 0           ; this file does not exist
result_label:
    db "result: ", 0
descriptor_label:
    db "next descriptor: ", 0

section .bss
buffer:
    resb 64

section .text
global _start

_start:
    lea rdi, [rel path]
    call print_file
    PRINT_STRING result_label
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rel no_such_path]
    call print_file
    PRINT_STRING result_label
    PRINT_DEC rax
    NEWLINE

    ; Open one more file. It gets the lowest number that is free.
    mov rax, 2
    lea rdi, [rel path]
    mov rsi, 0
    syscall
    PRINT_STRING descriptor_label
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; print_file(path): prints the file. Returns the number of bytes in rax, or the
; negative result of open if the file cannot be opened.
print_file:
    push rbx                     ; the descriptor
    push r12                     ; the number of bytes so far
    mov r12, 0

    mov rax, 2                   ; open, with the path already in rdi
    mov rsi, 0
    syscall
    mov rbx, rax                 ; @descriptor

    mov rax, 0                   ; @piece
    mov rdi, rbx
    lea rsi, [rel buffer]
    mov rdx, 64
    syscall

    add r12, rax
    mov rdx, rax
    mov rax, 1
    mov rdi, 1
    lea rsi, [rel buffer]
    syscall

    mov rax, r12                 ; @finish
    pop r12
    pop rbx
    ret
