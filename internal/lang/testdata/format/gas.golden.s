# GAS sample
    .intel_syntax noprefix
.section .data
msg: .ascii  "a, b;c#d"                 # text, with commas
.equ    LEN, 5
    .globl  _start
.text
_start:
    mov     rax, 1
    lea     rsi, [rip+msg]
    mov     rdx, LEN
.Lloop: dec     rdx
    jnz     .Lloop                      # again
    syscall
