# Practice: in how many places do two strands of DNA differ?
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .data
.balign 16
    .byte 0
strand1:                         # both are full of old letters
    .fill 112, 1, 'x'
strand2:
    .fill 112, 1, 'y'

.section .text
.global _start

_start:
    lea rdi, [rip + strand1]     # each strand is one line of input
    call read_line
    mov r12, rax
    lea rdi, [rip + strand2]
    call read_line

    mov rcx, rax
    mov rdx, r12
    lea rdi, [rip + strand1]
    lea rsi, [rip + strand2]
    call distance
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# distance(p, q, n, m): address of the strands in rdi and rsi, their lengths
# in rdx and rcx; the number of differences in rax, or -1 if n is not m
distance:
    mov rax, -1                  # @distance
    cmp rdx, rcx
    jne distance_done
    mov r8, 0                    # the differences
next_block:
    cmp rdx, 16
    jl next_pair
    movdqu xmm0, [rdi]
    movdqu xmm1, [rsi]
    pcmpeqb xmm0, xmm1
    pmovmskb eax, xmm0           # a 1 for each pair that is equal
    xor eax, 0xFFFF              # a 1 for each pair that differs
count_bits:
    test eax, eax
    jz bits_done
    lea ecx, [rax - 1]           # clear the lowest 1 bit
    and eax, ecx
    add r8, 1
    jmp count_bits
bits_done:
    add rdi, 16
    add rsi, 16
    sub rdx, 16
    jmp next_block
next_pair:                       # 0 to 15 pairs are left
    test rdx, rdx
    jz all_done
    mov al, [rdi]
    cmp al, [rsi]
    je same
    add r8, 1
same:
    add rdi, 1
    add rsi, 1
    sub rdx, 1
    jmp next_pair
all_done:
    mov rax, r8
distance_done:
    ret

# read_line(p): puts one line of input at the address in rdi and returns its
# length in rax, without the newline. It reads one character at a time.
read_line:
    push rbx
    push rbp
    mov rbx, rdi
    mov rbp, 0
next_char:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rbx + rbp]
    mov rdx, 1
    syscall
    cmp rax, 1
    jne end_of_line              # there is no more input
    cmp byte ptr [rbx + rbp], 10
    je end_of_line
    add rbp, 1
    cmp rbp, 110
    jne next_char
end_of_line:
    mov rax, rbp
    pop rbp
    pop rbx
    ret
