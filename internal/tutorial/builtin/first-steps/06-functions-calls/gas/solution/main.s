# Lesson 6: add up the best score of three rounds and exit with the total.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rdi, 23        # round 1: three scores
    mov rsi, 91
    mov rdx, 58
    call max3          # @call-max3
    mov rbx, rax       # rbx keeps the running total  @round-1

    mov rdi, 12        # round 2: three scores
    mov rsi, 30
    mov rdx, 64
    call max3
    add rbx, rax       # @round-2

    mov rdi, 40        # round 3: only two scores
    mov rsi, 17
    call max2          # @call-max2
    add rbx, rax       # @round-3

    mov rdi, rbx       # the status is the total
    mov rax, 60
    syscall

# max3(a, b, c): a in rdi, b in rsi, c in rdx, result in rax
max3:
    mov rax, rdi       # the largest so far is a
    cmp rsi, rax
    jle max3_try_c
    mov rax, rsi       # b is larger
max3_try_c:
    cmp rdx, rax
    jle max3_done
    mov rax, rdx       # c is larger
max3_done:
    ret

# max2(a, b): a in rdi, b in rsi, result in rax
max2:
    push rbx           # keep the caller's value
    mov rbx, rdi       # start with a
    cmp rbx, rsi
    jge max2_done
    mov rbx, rsi       # b is larger
max2_done:
    mov rax, rbx
    pop rbx            # and put it back
    ret
