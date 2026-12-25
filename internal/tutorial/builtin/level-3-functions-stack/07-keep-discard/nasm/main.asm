; Practice: keep the numbers that pass a test, and discard them.
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC, PRINT_STRING, NEWLINE

section .rodata
space:
    db " ", 0
align 8, db 0
tests:                           ; the address of each test function
    dq always, never, is_even, is_odd

section .bss
list:
    resb 80                      ; room for ten numbers
copy:
    resb 80

section .text
global _start

_start:
    GET_DEC rbx                  ; which test, 0 to 3
    GET_DEC r12                  ; how many numbers, 0 to 10
    cmp rbx, 3
    ja exit
    cmp r12, 10
    ja exit
    lea rcx, [rel tests]
    mov rbx, [rcx + rbx*8]       ; the address of the test
    mov r13, 0
read_next:
    cmp r13, r12
    je read_done
    GET_DEC rax
    lea rcx, [rel list]
    mov [rcx + r13*8], rax
    lea rcx, [rel copy]
    mov [rcx + r13*8], rax
    add r13, 1
    jmp read_next
read_done:

    lea rdi, [rel list]
    mov rsi, r12
    mov rdx, rbx
    call keep
    lea rdi, [rel list]
    mov rsi, rax
    call print_list

    lea rdi, [rel copy]
    mov rsi, r12
    mov rdx, rbx
    call discard
    lea rdi, [rel copy]
    mov rsi, rax
    call print_list

exit:
    mov rdi, 0
    mov rax, 60
    syscall

; keep(p, n, test): address of 8-byte numbers in rdi, how many in rsi, the
; address of a test in rdx. Moves the numbers that pass to the front of the
; list, in order, and returns how many there are in rax.
keep:
    mov rax, 0                   ; replace this line with your code  @keep
    ret

; discard(p, n, test): the same for the numbers that do not pass
discard:
    mov rax, 0                   ; replace this line with your code  @discard
    ret

; The tests get a number in rdi and return 1 (pass) or 0 in rax. They change
; other registers too, as a function is allowed to.
always:
    mov rax, 1
    jmp spoil
never:
    mov rax, 0
    jmp spoil
is_even:
    mov rax, rdi
    and rax, 1
    xor rax, 1
    jmp spoil
is_odd:
    mov rax, rdi
    and rax, 1
spoil:
    mov rcx, -1
    mov rdx, -1
    mov rsi, -1
    mov rdi, -1
    mov r8, -1
    mov r9, -1
    mov r10, -1
    mov r11, -1
    ret

; print_list(p, n): prints n numbers on one line
print_list:
    push rbx
    mov rbx, 0
print_next:
    cmp rbx, rsi
    je print_done
    cmp rbx, 0
    je print_number
    PRINT_STRING space
print_number:
    mov rax, [rdi + rbx*8]
    PRINT_DEC rax
    add rbx, 1
    jmp print_next
print_done:
    NEWLINE
    pop rbx
    ret
