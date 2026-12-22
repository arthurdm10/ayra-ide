# Lesson 3: compares and jumps to step through. Nothing to fix here.
.intel_syntax noprefix

.section .text
.global _start

_start:
    mov rax, 7
    mov rbx, 7
    cmp rax, rbx       # 7 - 7   @cmp-equal
    mov rax, 5         # mov leaves the flags alone  @after-equal
    cmp rax, rbx       # 5 - 7   @cmp-smaller
    mov rax, -1        # @after-smaller
    mov rbx, 1
    mov rcx, 1         # rcx = 1 will mean "less, signed"
    cmp rax, rbx       # -1 - 1  @before-jl
    jl signed_less     # signed: is rax < rbx?
    mov rcx, 0         # skipped when jl is taken
signed_less:
    mov rdx, 1         # rdx = 1 will mean "less, unsigned"  @before-jb
    jb unsigned_less   # unsigned: is rax < rbx?
    mov rdx, 0         # skipped when jb is taken
unsigned_less:
    mov rax, 60
    mov rdi, 0
    syscall
