# Source of gas/mystery. It holds the answer to the lesson, so it stays outside
# gas/ and nasm/, whose files the learner receives. build.sh builds it.
#
# The program asks for a code, reads one line and prints "Open." with status 0
# for "cardamom" and a newline, or "Locked." with status 1 for anything else.
.intel_syntax noprefix

.set CODE_LEN, 8

.section .rodata
prompt:
    .asciz "Code: "
stored:                          # stored[i] = (code[i] ^ 5) + i
    .asciz "feydhmpo"
open:
    .asciz "Open.\n"
locked:
    .asciz "Locked.\n"

.section .bss
line:
    .space 64

.section .text
.global _start

_start:
    lea rsi, [rip + prompt]
    mov edx, 6
    call print

    xor eax, eax                 # read(0, line, 64)
    xor edi, edi
    lea rsi, [rip + line]
    mov edx, 64
    syscall

    lea rdi, [rip + line]
    mov rsi, rax
    call check
    test eax, eax
    je 1f

    lea rsi, [rip + open]
    mov edx, 6
    call print
    xor edi, edi
    jmp 2f
1:
    lea rsi, [rip + locked]
    mov edx, 8
    call print
    mov edi, 1
2:
    mov eax, 60
    syscall

# check(line, length): 1 in eax if the line is the code and a newline, else 0.
check:
    cmp rsi, CODE_LEN + 1
    jne 3f
    cmp BYTE PTR [rdi + CODE_LEN], 10
    jne 3f
    lea rdx, [rip + stored]
    xor ecx, ecx
1:
    movzx eax, BYTE PTR [rdi + rcx]
    xor eax, 5
    add eax, ecx
    cmp al, BYTE PTR [rdx + rcx]
    jne 3f
    inc rcx
    cmp rcx, CODE_LEN
    jne 1b
    mov eax, 1
    ret
3:
    xor eax, eax
    ret

# print(text, length): rsi and rdx, as write wants them.
print:
    mov eax, 1
    mov edi, 1
    syscall
    ret

.section .note.GNU-stack, "", @progbits
