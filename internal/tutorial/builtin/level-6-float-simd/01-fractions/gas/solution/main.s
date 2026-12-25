# Lesson 1: a price that turns into 0, and an average that is missing.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
.balign 8
rate:
    .double 1.25
hundred:
    .double 100.0

.section .bss
.balign 8
items:
    .skip 50 * 8

.section .text
.global _start

_start:
    mov rdi, 2000                # 20.00, counted in cents
    call with_tip
    cvtsd2si rbx, xmm0
    PRINT_DEC rbx                # @tip
    NEWLINE

    GET_DEC r12                  # how many numbers, 1 to 50
    lea rax, [r12 - 1]
    cmp rax, 49
    ja exit
    lea rbx, [rip + items]
    mov r13, 0
read_item:
    GET_DEC rax
    mov [rbx + r13*8], rax
    add r13, 1
    cmp r13, r12
    jne read_item

    mov rdi, rbx
    mov rsi, r12
    call average
    mulsd xmm0, [rip + hundred]
    cvtsd2si rax, xmm0
    PRINT_DEC rax                # the average, in hundredths
    NEWLINE

exit:
    mov rdi, 0
    mov rax, 60
    syscall

# with_tip(cents): cents * 1.25 as a double in xmm0; cents is in rdi
with_tip:
    cvtsi2sd xmm0, rdi           # @load
    mulsd xmm0, [rip + rate]
    ret

# average(p, n): address of 8-byte integers in rdi, count in rsi;
# the average as a double in xmm0
average:
    pxor xmm0, xmm0              # the total  @average
    mov rcx, 0
add_item:
    cvtsi2sd xmm1, qword ptr [rdi + rcx*8]
    addsd xmm0, xmm1
    add rcx, 1
    cmp rcx, rsi
    jne add_item
    cvtsi2sd xmm1, rsi
    divsd xmm0, xmm1
    ret
