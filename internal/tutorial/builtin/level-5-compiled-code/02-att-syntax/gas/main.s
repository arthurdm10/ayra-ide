# Lesson 2: functions translated from AT&T syntax.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .data
list:
    .long 40, 25, 58, 12, -7

.section .text
.global _start

_start:
    lea rdi, [rip + list]
    mov rsi, 1
    call gap                     # list[2] - list[1]
    PRINT_DEC rax                # @gap-result
    NEWLINE

    GET_DEC rsi                  # how many items
    GET_DEC rdx                  # the limit
    lea rdi, [rip + list]
    call count_over
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# gap(list, i): list[i+1] - list[i]
#
#   movl 4(%rdi,%rsi,4), %eax
#   subl (%rdi,%rsi,4), %eax
#   ret
gap:
    mov eax, [rdi + rsi*4 + 4]
    sub [rdi + rsi*4], eax       # @gap-sub
    ret

# count_over(list, n, limit): how many of the n items are above limit
count_over:
    mov rax, 0                   # replace this line with your code  @translate
    ret
