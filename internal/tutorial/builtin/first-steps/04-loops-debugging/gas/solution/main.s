# Lesson 4: add up the numbers from 10 down to 1.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rcx, 10        # the counter
    mov rax, 0         # the total
again:
    # Add the counter to the total here.  @body
    add rax, rcx       # total = total + counter
    dec rcx            # one trip fewer to go  @loop
    jnz again          # go back while rcx is not zero
    mov rdi, rax       # the status to report  @done
    mov rax, 60        # exit
    syscall
