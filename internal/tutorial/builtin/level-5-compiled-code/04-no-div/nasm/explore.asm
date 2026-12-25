; Lesson 4: dividing by 10 with a multiplication, and by 8 with a shift.
default rel

section .text
global _start

_start:
    ; Divide 57 by 10 in small steps.
    mov eax, 57
    mov edx, 0xCCCCCCCD
    imul rax, rdx
    shr rax, 32                  ; @high-half
    mov rbx, rax                 ; @high-half-done
    shr rbx, 3

    ; Divide -9 by 8 with only a shift.
    mov rcx, -9
    sar rcx, 3                   ; @shift
    mov rbx, rcx                 ; @shift-done

    mov edi, 57
    call tenth
    mov rbx, rax

    mov rdi, 0
    mov rax, 60
    syscall

; x / 10 for a 32-bit number without a sign, by GCC 16.2.1 with -O2,
; rewritten for NASM
tenth:
    mov eax, edi                 ; @tenth
    mov edx, 3435973837
    imul rax, rdx
    shr rax, 35
    ret
