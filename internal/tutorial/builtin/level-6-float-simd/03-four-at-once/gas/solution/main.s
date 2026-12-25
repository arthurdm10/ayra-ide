# Lesson 3: four subtractions that crash, and a sum that is missing.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
.balign 16
morning:                         # the shelf number, then the stock of four items
    .long 7, 60, 45, 30, 25
.balign 16
evening:
    .long 7, 48, 45, 21, 5

.section .data
.balign 16
list:                            # full of old values, as memory often is
    .rept 60
    .long 1000000
    .endr

.section .text
.global _start

_start:
    lea rdi, [rip + morning + 4] # skip the shelf number
    lea rsi, [rip + evening + 4]
    call sold
    pshufd xmm1, xmm0, 0xFF      # @sold-done
    movd eax, xmm0               # lane 0, the first item
    PRINT_DEC rax
    NEWLINE
    movd eax, xmm1               # lane 3, the last item
    PRINT_DEC rax
    NEWLINE

    GET_DEC r12                  # how many numbers, 0 to 50
    cmp r12, 50
    ja exit
    lea rbx, [rip + list + 4]
    mov r13, 0
read_item:
    cmp r13, r12
    je read_done
    GET_DEC rax
    mov [rbx + r13*4], eax
    add r13, 1
    jmp read_item
read_done:
    mov rdi, rbx
    mov rsi, r12
    call sum
    movsxd rax, eax
    PRINT_DEC rax
    NEWLINE

exit:
    mov rdi, 0
    mov rax, 60
    syscall

# sold(p, q): four 4-byte integers at rdi minus the four at rsi, in xmm0
sold:
    movdqu xmm0, [rdi]           # @sold
    movdqu xmm1, [rsi]
    psubd xmm0, xmm1
    ret

# sum(p, n): address of 4-byte integers in rdi, count in rsi; the sum in eax
sum:
    pxor xmm0, xmm0              # four totals  @sum
next_four:
    cmp rsi, 4
    jl four_done
    movdqu xmm1, [rdi]
    paddd xmm0, xmm1
    add rdi, 16
    sub rsi, 4
    jmp next_four
four_done:
    pshufd xmm1, xmm0, 0x4E      # add the four totals together
    paddd xmm0, xmm1
    pshufd xmm1, xmm0, 0xB1
    paddd xmm0, xmm1
    movd eax, xmm0
next_one:                        # 0 to 3 items are left
    test rsi, rsi
    jz sum_done
    add eax, [rdi]
    add rdi, 4
    sub rsi, 1
    jmp next_one
sum_done:
    ret
