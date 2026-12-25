; Lesson 2: a program with its AT&T version beside it. NASM reads only Intel
; syntax, so the AT&T lines are comments.
default rel

section .data
list:
    dd 12, 25, 40, 58, -3

section .text
global _start

_start:
    lea rbx, [rel list]          ; leaq list(%rip), %rbx
    mov rcx, 1                   ; movq $1, %rcx
    mov eax, [rbx + rcx*4 + 4]   ; movl 4(%rbx,%rcx,4), %eax  @load
    sub eax, ecx                 ; subl %ecx, %eax  @subtract
    mov edx, eax                 ; movl %eax, %edx  @subtracted

    mov rdi, 0                   ; movq $0, %rdi
    mov rax, 60                  ; movq $60, %rax
    syscall                      ; syscall

; Written by GCC 16.2.1 with -O2. Names of labels were changed.
; The list is in rdi, the number of items in rsi and the limit in edx.
;
; count_over:                    @count-over
;     movl %edx, %ecx
;     testq %rsi, %rsi
;     jle none
;     leaq (%rdi,%rsi,4), %rsi
;     xorl %eax, %eax
; next_item:
;     xorl %edx, %edx
;     cmpl (%rdi), %ecx
;     setl %dl
;     addq $4, %rdi
;     addq %rdx, %rax
;     cmpq %rdi, %rsi
;     jne next_item
;     ret
; none:
;     xorl %eax, %eax
;     ret
