# Goals per match: a row for each match, then the total.
.intel_syntax noprefix
.include "io64.s"                # PRINT_STRING, PRINT_DEC and NEWLINE

.section .data
total_text:
    .asciz "total="
mark:
    .ascii "#"
ending:
    .ascii " 0\n"                # the 0 is replaced by the digit to show
text:
    .skip 100

.section .text
.global _start

_start:
    call read_line               # one digit for each match
    lea r12, [rip + text]        # address of the next digit
    mov rbx, 0                   # goals so far
next_match:
    movzx rdi, byte ptr [r12]
    cmp rdi, '0'
    jl all_done                  # the end of the line
    sub rdi, '0'
    add rbx, rdi
    call print_row               # @row
    add r12, 1                   # @after-row
    jmp next_match
all_done:
    PRINT_STRING total_text
    PRINT_DEC rbx
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# print_row(n): n marks, a space, the digit n and a newline
print_row:
    push r13
    mov r13, rdi                 # n, needed twice
    call print_bar               # @bar
    mov rdi, r13
    call print_ending            # @ending
    pop r13
    ret

# print_bar(n): n marks, one write for each
print_bar:
    mov r8, rdi                  # how many to print
    mov rcx, 0                   # how many are printed
next_mark:
    cmp rcx, r8
    jge bar_done
    mov rax, 1
    mov rdi, 1
    lea rsi, [rip + mark]
    mov rdx, 1
    syscall
    add rcx, 1
    jmp next_mark
bar_done:
    ret

# print_ending(n): a space, the digit n and a newline
print_ending:
    lea rsi, [rip + ending]
    mov rbx, rdi
    add rbx, '0'                 # from a number to its character
    mov byte ptr [rsi + 1], bl
    mov rax, 1
    mov rdi, 1
    mov rdx, 3
    syscall
    ret

# read_line: puts one line of input in text, with a zero after it.
# There is nothing to repair in here.
read_line:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + text]
    mov rdx, 99
    syscall
    ret
