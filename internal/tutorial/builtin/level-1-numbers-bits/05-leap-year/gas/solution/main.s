# Practice: decide whether a year is a leap year.
.intel_syntax noprefix
.include "io64.s"            # GET_DEC, PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    GET_DEC rdi              # read a number from the input
    call leap_year
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# leap_year(year): year in rdi; result in rax, 1 for a leap year and 0 otherwise
leap_year:
    mov rax, rdi             # @leap
    mov rdx, 0
    mov rcx, 100
    div rcx                  # rax = year / 100, rdx = the rest
    cmp rdx, 0
    jne check_four
    mov rdi, rax             # a century: 400 divides it if 4 divides year / 100
check_four:
    mov rax, 0
    and rdi, 3               # the remainder after dividing by 4
    cmp rdi, 0
    jne leap_done
    mov rax, 1
leap_done:
    ret
