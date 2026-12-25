# Lesson 3: measure a city's name, then turn a sign into capitals.
.intel_syntax noprefix
.include "io64.s"                # PRINT_STRING, PRINT_DEC and NEWLINE

.section .rodata
city:
    .asciz "Lisbon"              # @city
country:
    .asciz "Portugal"

.section .data
sign:
    .asciz "Room 12b {zone a}"

.section .text
.global _start

_start:
    PRINT_STRING city
    NEWLINE
    lea rdi, [rip + city]
    call length
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + sign]
    call capitals
    PRINT_STRING sign
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# length(p): address of a string in rdi, number of bytes before the zero in rax
length:
    mov rax, 0
next_byte:
    cmp byte ptr [rdi + rax], 0  # @compare
    je length_done
    add rax, 1
    jmp next_byte
length_done:
    ret                          # @length-done

# capitals(p): address of a string in rdi; changes a to z into A to Z in place
capitals:
    movzx eax, byte ptr [rdi]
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
    ret                          # @capitals
