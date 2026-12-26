# Lesson 5: count the words of one text in two pieces.
.intel_syntax noprefix

.section .rodata
text:
    .ascii "the harbour"

.section .text
.global _start

_start:
    lea rdi, [rip + text]        # @first
    mov rsi, 8                   # the first piece has 8 bytes
    call count_words
    mov rbx, rax

    lea rdi, [rip + text + 8]
    mov rsi, 3                   # the second piece has the other 3
    call count_words
    add rbx, rax

    mov rdi, 0                   # @total
    mov rax, 60
    syscall

# count_words(p, n): how many words the n bytes at address p have
count_words:
    mov rax, 0
    mov r8, 0                    # 1 inside a word
next_byte:
    cmp rsi, 0
    je counted
    cmp byte ptr [rdi], ' '
    je white
    cmp r8, 0
    jne advance                  # still the same word
    mov r8, 1
    add rax, 1
    jmp advance
white:
    mov r8, 0
advance:
    add rdi, 1
    sub rsi, 1
    jmp next_byte
counted:
    ret
