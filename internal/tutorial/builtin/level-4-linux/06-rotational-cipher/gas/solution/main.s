# Practice: shift every letter of a text by a key.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC

.section .bss
buffer:
    .space 64

.section .text
.global _start

_start:
    GET_DEC rbx                  # the key, from the first line of the input

next_piece:                      # @cipher
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + buffer]
    mov rdx, 64
    syscall
    cmp rax, 0
    jle finished
    mov r12, rax                 # bytes in this piece

    mov r13, 0
next_byte:
    lea rsi, [rip + buffer]
    movzx edi, byte ptr [rsi + r13]
    mov rsi, rbx
    call rotate
    lea rsi, [rip + buffer]
    mov [rsi + r13], al
    add r13, 1
    cmp r13, r12
    jne next_byte

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + buffer]
    mov rdx, r12
    syscall
    jmp next_piece

finished:
    mov rdi, 0
    mov rax, 60
    syscall

# rotate(character, key): the shifted character in rax
rotate:
    mov rax, rdi
    mov ecx, 'a'                 # the first letter of its alphabet
    cmp rdi, 'a'
    jb try_capital
    cmp rdi, 'z'
    jbe shift
try_capital:
    mov ecx, 'A'
    cmp rdi, 'A'
    jb rotate_done
    cmp rdi, 'Z'
    ja rotate_done
shift:
    sub rax, rcx                 # 0 to 25
    add rax, rsi
    cmp rax, 26
    jb in_alphabet
    sub rax, 26
in_alphabet:
    add rax, rcx
rotate_done:
    ret
