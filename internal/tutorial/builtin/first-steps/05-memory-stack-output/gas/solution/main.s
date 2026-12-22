# Lesson 5: put a digit into a line of text, then print the line.
.intel_syntax noprefix

.section .data                   # @section
msg:
    .ascii "3 + 4 = ?\n"
msg_len = . - msg                # the number of bytes in msg

.section .text
.global _start

_start:
    mov rax, 3
    add rax, 4
    add rax, 48                  # 48 is the code of the character 0
    mov [rip + msg + 8], al      # replace the question mark  @store
    # Print msg with the write system call here.  @print
    mov rax, 1                   # write
    mov rdi, 1                   # standard output
    lea rsi, [rip + msg]         # the address of the first byte
    mov rdx, msg_len             # how many bytes
    syscall
    mov rdi, 0                   # the status to report  @exit
    mov rax, 60                  # exit
    syscall
