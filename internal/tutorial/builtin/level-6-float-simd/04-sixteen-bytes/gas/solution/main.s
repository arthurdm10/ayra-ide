# Lesson 4: the first match in a mask, and a count that is missing.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .rodata
.balign 16
letters:
    .fill 16, 1, 'e'

.section .data
.balign 16
    .byte 0
text:                            # full of old letters, as memory often is
    .fill 255, 1, 'e'

.section .text
.global _start

_start:
    mov edi, 0x108               # matches at 3 and 8
    call first
    PRINT_DEC rax
    NEWLINE
    mov edi, 0                   # no match
    call first
    mov rbx, rax                 # @none
    PRINT_DEC rbx
    NEWLINE

    call read_line               # up to 200 characters
    lea rdi, [rip + text]
    mov rsi, rax
    call count
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# first(mask): the position of the lowest 1 bit of edi in rax, or -1
first:
    mov rax, -1
    test edi, edi
    jz first_done
    bsf eax, edi                 # @first
first_done:
    ret

# count(p, n): address of a text in rdi, its length in rsi;
# how many times the letter e is in it, in rax
count:
    mov r8, 0                    # the count  @count
next_block:
    cmp rsi, 16
    jl next_byte
    movdqu xmm0, [rdi]
    pcmpeqb xmm0, [rip + letters]
    pmovmskb eax, xmm0
count_bits:
    test eax, eax
    jz bits_done
    lea edx, [rax - 1]           # clear the lowest 1 bit
    and eax, edx
    add r8, 1
    jmp count_bits
bits_done:
    add rdi, 16
    sub rsi, 16
    jmp next_block
next_byte:                       # 0 to 15 characters are left
    test rsi, rsi
    jz count_done
    cmp byte ptr [rdi], 'e'
    jne not_e
    add r8, 1
not_e:
    add rdi, 1
    sub rsi, 1
    jmp next_byte
count_done:
    mov rax, r8
    ret

# read_line: puts one line of input in text and its length in rax
read_line:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + text]
    mov rdx, 200
    syscall
    cmp rax, 1
    jl no_input
    cmp byte ptr [rsi + rax - 1], 10
    jne line_done
    sub rax, 1                   # leave the newline out
line_done:
    ret
no_input:
    mov rax, 0
    ret
