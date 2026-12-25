; Lesson 3: measure a city's name, then turn a sign into capitals.
default rel
%include "io64.inc"              ; PRINT_STRING, PRINT_DEC and NEWLINE

section .rodata
city:
    db "Lisbon", 0               ; @city
country:
    db "Portugal", 0

section .data
sign:
    db "Room 12b {zone a}", 0

section .text
global _start

_start:
    PRINT_STRING city
    NEWLINE
    lea rdi, [rel city]
    call length
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rel sign]
    call capitals
    PRINT_STRING sign
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; length(p): address of a string in rdi, number of bytes before the zero in rax
length:
    mov rax, 0
next_byte:
    cmp byte [rdi + rax], 0      ; @compare
    je length_done
    add rax, 1
    jmp next_byte
length_done:
    ret                          ; @length-done

; capitals(p): address of a string in rdi; changes a to z into A to Z in place
capitals:
    movzx eax, byte [rdi]
    cmp al, 0
    je capitals_done
    cmp al, 'a'
    jb keep
    cmp al, 'z'
    ja keep
    sub al, 32
    mov [rdi], al
keep:
    add rdi, 1
    jmp capitals
capitals_done:
    ret                          ; @capitals
