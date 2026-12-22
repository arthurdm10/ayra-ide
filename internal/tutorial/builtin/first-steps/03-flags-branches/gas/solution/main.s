# Lesson 3: exit with the larger of two signed values.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rdi, 23        # a
    mov rsi, 91        # b

    mov rax, rdi       # result = a  @max
    cmp rax, rsi       # @compare
    jge done           # @branch
    mov rax, rsi       # result = b
done:
    mov rdi, rax       # the result is the exit status
    mov rax, 60
    syscall
