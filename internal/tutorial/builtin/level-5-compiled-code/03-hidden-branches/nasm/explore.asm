; Lesson 3: an if without a jump, and a switch with a single one.
; GCC 16.2.1 wrote both functions with -O2. Names and comments were added,
; and the code is rewritten for NASM.
default rel

section .rodata
align 8, db 0
table:
    dq block_c                   ; @table
    dq block_d
    dq block_e
    dq block_a
    dq block_b

section .text
global _start

_start:
    mov rdi, 70
    mov rsi, 50
    call at_most
    mov rbx, rax

    mov rdi, 2                   ; code
    mov rsi, 30                  ; a
    mov rdx, 12                  ; b
    call pick
    mov rbx, rax                 ; @pick-done

    mov rdi, 0
    mov rax, 60
    syscall

; at_most(value, limit)
at_most:
    cmp rdi, rsi
    mov rax, rsi
    cmovle rax, rdi              ; @cmov
    ret                          ; @cmov-done

; pick(code, a, b)
pick:
    cmp rdi, 4
    ja other_code
    jmp qword [table + rdi*8]    ; @jump
block_a:
    mov rax, rdx
    sub rax, rsi
    ret
block_b:
    mov rax, rsi
    and rax, rdx
    ret
block_c:
    mov rax, rsi
    imul rax, rdx
    ret
block_d:
    lea rax, [rsi+rdx]
    ret
block_e:
    mov rax, rsi
    sub rax, rdx
    ret
other_code:
    xor eax, eax
    ret
