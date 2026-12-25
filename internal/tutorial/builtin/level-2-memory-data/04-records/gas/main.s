# Lesson 4: work out what an order costs, then read the size of a picture.
.intel_syntax noprefix
.include "io64.s"                # PRINT_DEC and NEWLINE

.section .rodata
.balign 8
order:
    .byte 'A'                    # kind   @order
.balign 4
    .int 12                      # count
.balign 8
    .quad 250                    # price

png:                             # the first 24 bytes of a PNG picture
    .byte 0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a
    .byte 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52
    .byte 0x00, 0x00, 0x02, 0x80    # width   @width
    .byte 0x00, 0x00, 0x01, 0xe0    # height

.section .text
.global _start

_start:
    lea rdi, [rip + order]
    call cost
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + png + 16]
    call read_big
    PRINT_DEC rax
    NEWLINE

    lea rdi, [rip + png + 20]
    call read_big
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# cost(p): address of an order in rdi, count * price in rax
cost:
    movsxd rax, dword ptr [rdi + 1]    # @count
    mov rdx, [rdi + 5]           # @price
    imul rax, rdx
    ret                          # @cost-done

# read_big(p): address in rdi; four bytes, highest first, as a number in rax
read_big:
    mov rax, 0                   # replace this line with your code  @read
    ret
