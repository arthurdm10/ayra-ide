# Lesson 2: a program in AT&T syntax. There is no .intel_syntax line.

.section .data
list:
    .long 12, 25, 40, 58, -3

.section .text
.global _start

_start:
    leaq list(%rip), %rbx
    movq $1, %rcx
    movl 4(%rbx,%rcx,4), %eax    # @load
    subl %ecx, %eax              # @subtract
    movl %eax, %edx              # @subtracted

    leaq list(%rip), %rdi        # the list
    movq $5, %rsi                # how many items
    movl $20, %edx               # the limit
    call count_over
    movq %rax, %rbx

    movq $0, %rdi
    movq $60, %rax
    syscall

# Written by GCC 16.2.1 with -O2. Names of labels were changed.
count_over:
    movl %edx, %ecx              # @count-over
    testq %rsi, %rsi
    jle none
    leaq (%rdi,%rsi,4), %rsi
    xorl %eax, %eax
next_item:
    xorl %edx, %edx
    cmpl (%rdi), %ecx
    setl %dl
    addq $4, %rdi
    addq %rdx, %rax
    cmpq %rdi, %rsi
    jne next_item
    ret
none:
    xorl %eax, %eax
    ret
