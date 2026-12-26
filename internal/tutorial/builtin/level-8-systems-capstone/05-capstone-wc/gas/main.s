# Lesson 5: a small wc. It counts the lines, words and bytes of files.
.intel_syntax noprefix

.section .rodata
dash:
    .asciz "-"
space:
    .asciz " "
newline:
    .asciz "\n"
complaint_start:
    .asciz "wc: "
complaint_end:
    .asciz ": cannot be read\n"

.section .bss
buffer:
    .space 64
lines:                           # the totals of one file
    .space 8
words:
    .space 8
bytes:
    .space 8
in_word:                         # 1 if the last byte was part of a word
    .space 8
digits:                          # room for the largest 64-bit number
    .space 20
digits_end:

.section .text
.global _start

_start:
    mov r12, [rsp]               # argc
    lea r13, [rsp + 8]           # the address of argv[0]
    mov r14, 0                   # the exit code
    mov rbx, 1                   # argv[0] is the program itself
    cmp r12, 1
    jg next_path
    lea rdi, [rip + dash]        # no arguments: count the input
    call count_file
    mov r14, rax
    jmp finish
next_path:
    cmp rbx, r12
    je finish
    mov rdi, [r13 + rbx*8]
    call count_file
    or r14, rax                  # one failure makes the exit code 1
    add rbx, 1
    jmp next_path
finish:
    mov rdi, r14
    mov rax, 60
    syscall

# count_file(path): counts one file and prints a line about it. Returns 0 in
# rax, or 1 if the file cannot be read.
count_file:
    push rbx                     # the descriptor
    push r12                     # the path
    push r13                     # the last result of read
    mov r12, rdi
    mov qword ptr [rip + lines], 0
    mov qword ptr [rip + words], 0
    mov qword ptr [rip + bytes], 0
    mov qword ptr [rip + in_word], 0
    call open_input
    mov rbx, rax                 # @opened
    # Step 1: go to cannot_read if rbx is negative.

    # Step 2: read the file piece by piece, and count each piece.

    # Step 1: close the descriptor.

    # Step 2: go to cannot_read if the last read failed.

    mov rdi, [rip + lines]       # @counted
    call print_number
    mov rdi, [rip + words]
    call print_number
    mov rdi, [rip + bytes]
    call print_number
    mov rdi, 1
    mov rsi, r12
    call print_text
    mov rdi, 1
    lea rsi, [rip + newline]
    call print_text
    mov rax, 0
    jmp count_file_done
cannot_read:
    mov rdi, 2                   # messages about errors go to descriptor 2
    lea rsi, [rip + complaint_start]
    call print_text
    mov rdi, 2
    mov rsi, r12
    call print_text
    mov rdi, 2
    lea rsi, [rip + complaint_end]
    call print_text
    mov rax, 1
count_file_done:
    pop r13
    pop r12
    pop rbx
    ret

# open_input(path): opens the file for reading. Returns the descriptor in rax,
# or a negative error. The path "-" means the input, descriptor 0.
open_input:
    mov rax, 0                   # Step 1: replace this line.
    ret

# count_piece(p, n): adds the n bytes at address p to lines, words and bytes.
# A word can begin in one piece and end in the next, so in_word is kept.
count_piece:
    ret                          # Step 2: replace this line.

# print_number(n): prints the number in rdi and a space
print_number:
    lea rsi, [rip + digits_end]
    call u64_to_str
    mov rsi, rax                 # rdx holds the length already
    mov rax, 1
    mov rdi, 1
    syscall
    mov rdi, 1
    lea rsi, [rip + space]
    call print_text
    ret

# u64_to_str(n, end): writes the unsigned number n in decimal. The last digit
# goes to the byte before the address end. Returns the address of the first
# digit in rax and the number of digits in rdx.
u64_to_str:
    sub rsi, 1                   # Step 3: replace these lines.
    mov byte ptr [rsi], '0'
    mov rax, rsi
    mov rdx, 1
    ret

# print_text(descriptor, text): writes a string that ends with a zero
print_text:
    mov rdx, 0
measure_next:
    cmp byte ptr [rsi + rdx], 0
    je measured
    add rdx, 1
    jmp measure_next
measured:
    mov rax, 1
    syscall
    ret
