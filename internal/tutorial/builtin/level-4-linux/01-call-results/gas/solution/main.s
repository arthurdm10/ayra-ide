# Lesson 1: a ferry timetable whose program never looks at a result.
.intel_syntax noprefix

.section .rodata
title:
    .ascii "Ferry times\n"
title_len = . - title
notice:                          # no notice today, so the text is empty
    .ascii ""
notice_len = . - notice
departure:
    .ascii "09:15 Island\n"
departure_len = . - departure
saved:
    .ascii "saved to the log\n"
saved_len = . - saved

.section .text
.global _start

_start:
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + title]       # @title
    mov rdx, OFFSET title_len
    syscall
    mov rdi, rax                 # @title-result
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + notice]
    mov rdx, OFFSET notice_len
    syscall
    mov rdi, rax
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + departure]
    mov rdx, OFFSET departure_len
    syscall
    mov rdi, rax
    call check

    # Copy the departure to a log. Nobody opened one, so this call fails.
    mov rax, 1
    mov rdi, 99
    lea rsi, [rip + departure]
    mov rdx, OFFSET departure_len
    syscall
    mov rdi, rax
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + saved]
    mov rdx, OFFSET saved_len
    syscall

    mov rdi, 0
    mov rax, 60
    syscall

# check(result): result of a system call in rdi. Returns if the call worked and
# ends the program with status 1 if it failed.
check:
    cmp rdi, 0
    jl failed
    ret                          # @check
failed:
    mov rdi, 1
    mov rax, 60
    syscall
