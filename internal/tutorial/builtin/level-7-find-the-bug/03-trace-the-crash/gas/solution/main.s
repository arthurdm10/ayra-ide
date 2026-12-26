# Lesson 3: a till that takes orders and keeps the stock up to date.
.intel_syntax noprefix

.section .rodata
total_label:                     # each label has 9 bytes
    .ascii "total    "
left_label:
    .ascii "left     "
takings_label:
    .ascii "takings  "

.section .data
items:                           # one line per item: price, number in stock
    .quad 3, 40
    .quad 8, 25
    .quad 5, 60
takings:
    .quad 0
key:
    .byte 0
digits:                          # a number is written here, from the right
    .space 20
line_end:
    .byte 10

.section .text
.global _start

_start:
next_order:
    call read_number             # which item, 1 to 3, or 0 to close the till
    cmp rax, 0
    je close_till
    mov rbx, rax
    call read_number             # how many of them
    mov rsi, rax
    mov rdi, rbx
    call sell
    lea rdi, [rip + total_label]
    mov rsi, rax
    call print_line
    jmp next_order

close_till:
    lea rbx, [rip + items]
    mov r12, 3
next_item:
    lea rdi, [rip + left_label]
    mov rsi, [rbx + 8]
    call print_line
    add rbx, 16
    dec r12
    jnz next_item

    lea rdi, [rip + takings_label]
    mov rsi, [rip + takings]
    call print_line

    mov rdi, 0
    mov rax, 60
    syscall

# sell: takes the number of an item in rdi and how many are wanted in rsi,
# updates takings and the stock, and returns what the order costs in rax
sell:
    lea rdx, [rip + items]
    dec rdi
    shl rdi, 4                   # 16 bytes for each item
    add rdx, rdi

    mov rax, [rdx]
    imul rax, rsi

    cmp rsi, 10                  # ten or more: pay three quarters
    jl full_price
    mov rcx, 3
    imul rax, rcx
    shr rax, 2
full_price:

    cmp rax, 20                  # under 20: pay 4 for delivery
    jge delivery_done
    add rax, 4
delivery_done:

    add [rip + takings], rax
    mov rcx, [rdx + 8]           # @stock
    sub rcx, rsi
    mov [rdx + 8], rcx
    ret

# The functions below have no bug.

# read_number: returns the next number of the input in rax, 0 at the end
read_number:
    push rbx
    mov rbx, 0
skip_gap:
    call read_key
    cmp rax, ' '
    je skip_gap
    cmp rax, 10
    je skip_gap
next_digit:
    sub rax, '0'
    jl number_done
    imul rbx, rbx, 10
    add rbx, rax
    call read_key
    jmp next_digit
number_done:
    mov rax, rbx
    pop rbx
    ret

# read_key: returns the next byte of the input in rax, 0 at the end
read_key:
    mov rax, 0
    mov rdi, 0
    lea rsi, [rip + key]
    mov rdx, 1
    syscall
    cmp rax, 1
    jne key_done
    movzx rax, byte ptr [rip + key]
key_done:
    ret

# print_line: prints the label at rdi, the number in rsi and a newline
print_line:
    push rsi
    mov rax, 1
    mov rsi, rdi
    mov rdi, 1
    mov rdx, 9
    syscall
    pop rax

    lea rsi, [rip + line_end]
    mov rcx, 10
put_digit:
    mov rdx, 0
    div rcx
    add dl, '0'
    dec rsi
    mov [rsi], dl
    cmp rax, 0
    jne put_digit

    lea rdx, [rip + line_end + 1]
    sub rdx, rsi
    mov rax, 1
    mov rdi, 1
    syscall
    ret
