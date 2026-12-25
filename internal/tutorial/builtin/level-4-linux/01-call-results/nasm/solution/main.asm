; Lesson 1: a ferry timetable whose program never looks at a result.
default rel

section .rodata
title:
    db "Ferry times", 10
title_len equ $ - title
notice:                          ; no notice today, so the text is empty

notice_len equ $ - notice
departure:
    db "09:15 Island", 10
departure_len equ $ - departure
saved:
    db "saved to the log", 10
saved_len equ $ - saved

section .text
global _start

_start:
    mov rax, 1
    mov rdi, 1
    lea rsi, [rel title]         ; @title
    mov rdx, title_len
    syscall
    mov rdi, rax                 ; @title-result
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rel notice]
    mov rdx, notice_len
    syscall
    mov rdi, rax
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rel departure]
    mov rdx, departure_len
    syscall
    mov rdi, rax
    call check

    ; Copy the departure to a log. Nobody opened one, so this call fails.
    mov rax, 1
    mov rdi, 99
    lea rsi, [rel departure]
    mov rdx, departure_len
    syscall
    mov rdi, rax
    call check

    mov rax, 1
    mov rdi, 1
    lea rsi, [rel saved]
    mov rdx, saved_len
    syscall

    mov rdi, 0
    mov rax, 60
    syscall

; check(result): result of a system call in rdi. Returns if the call worked and
; ends the program with status 1 if it failed.
check:
    cmp rdi, 0
    jl failed
    ret                          ; @check
failed:
    mov rdi, 1
    mov rax, 60
    syscall
