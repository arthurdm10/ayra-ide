# Lesson 3: a switch that trusts its input, and one that is missing.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
.balign 8
hours_table:
    .quad hours_0
    .quad hours_1
    .quad hours_2
    .quad hours_3
notice:
    .asciz "The library is closed on every day that is not in the table above.\n"

.section .data
days:
    .quad 1, 3, 9, 4, -1
days_end:

.section .text
.global _start

_start:
    lea rbx, [rip + days]
    lea r12, [rip + days_end]
next_day:
    mov rdi, [rbx]
    call hours
    PRINT_DEC rax
    NEWLINE
    add rbx, 8
    cmp rbx, r12
    jne next_day

    GET_DEC rdi                  # code
    GET_DEC rsi                  # x
    call apply
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# hours(day): how long the library is open on that day, 0 for unknown days
hours:
    jmp [hours_table + rdi*8]    # @hours-jump
hours_0:
    mov rax, 8
    ret
hours_1:
    mov rax, 8
    ret
hours_2:
    mov rax, 6
    ret
hours_3:
    mov rax, 4
    ret
closed:
    mov rax, 0                   # @closed
    ret

# apply(code, x): a different calculation for each code
apply:
    mov rax, 0                   # replace this line with your code  @apply
    ret
