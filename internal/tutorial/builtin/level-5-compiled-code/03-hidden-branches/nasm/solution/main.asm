; Lesson 3: a switch that trusts its input, and one that is missing.
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC and NEWLINE

section .rodata
align 8, db 0
hours_table:
    dq hours_0
    dq hours_1
    dq hours_2
    dq hours_3
notice:
    db "The library is closed on every day that is not in the table above.", 10, 0
align 8, db 0
apply_table:
    dq apply_other               ; 0
    dq apply_1
    dq apply_2
    dq apply_3
    dq apply_other               ; 4
    dq apply_5

section .data
days:
    dq 1, 3, 9, 4, -1
days_end:

section .text
global _start

_start:
    lea rbx, [rel days]
    lea r12, [rel days_end]
next_day:
    mov rdi, [rbx]
    call hours
    PRINT_DEC rax
    NEWLINE
    add rbx, 8
    cmp rbx, r12
    jne next_day

    GET_DEC rdi                  ; code
    GET_DEC rsi                  ; x
    call apply
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; hours(day): how long the library is open on that day, 0 for unknown days
hours:
    cmp rdi, 3
    ja closed
    jmp [hours_table + rdi*8]    ; @hours-jump
hours_0:
    mov rax, 8
    ret
hours_1:
    mov rax, 8
    ret
hours_2:
    mov rax, 6
    ret
hours_3:
    mov rax, 4
    ret
closed:
    mov rax, 0                   ; @closed
    ret

; apply(code, x): a different calculation for each code
apply:
    cmp rdi, 5                   ; @apply
    ja apply_other
    jmp [apply_table + rdi*8]
apply_1:
    lea rax, [rsi + 10]
    ret
apply_2:
    lea rax, [rsi + rsi]
    ret
apply_3:
    mov rax, rsi
    neg rax
    ret
apply_5:
    mov rax, rsi
    imul rax, rsi
    ret
apply_other:
    mov rax, 0
    ret
