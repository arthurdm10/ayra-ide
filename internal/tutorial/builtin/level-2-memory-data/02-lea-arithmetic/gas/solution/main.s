# Lesson 2: work out the price of an order, then read cells of a grid.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .rodata
grid:                            # 3 rows of 5 one-byte cells
    .byte 10, 11, 12, 13, 14
    .byte 20, 21, 22, 23, 24
    .byte 30, 31, 32, 33, 34

.section .text
.global _start

_start:
    mov rdi, 12                  # 12 tickets
    mov rsi, 5                   # plus 5 for delivery
    call order_price
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + grid]
    mov rsi, 1                   # row 1
    mov rdx, 2                   # column 2
    call cell
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + grid]
    mov rsi, 2
    mov rdx, 0
    call cell
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# order_price(tickets, delivery): 9 for each ticket, plus the delivery
order_price:
    lea rax, [rdi + rdi*8]       # @price
    add rax, rsi
    ret                          # @price-done

# cell(grid, row, column): address in rdi, row in rsi, column in rdx
cell:
    lea rax, [rsi + rsi*4]       # row * 5  @cell
    add rax, rdx                 # plus the column
    movzx eax, byte ptr [rdi + rax]
    ret
