# Lesson 4: print a price with printf, then sort a list with qsort.
.intel_syntax noprefix

.section .rodata
price_format:
    .asciz "%s %.2f\n"
drink:
    .asciz "Coffee"
.balign 8
price:
    .double 2.5
item_format:
    .asciz "%d\n"

.section .data
list:
    .long 7, 2000000000, -2000000000, 12, -3, 7

.section .text
.global main

main:
    push rbx
    call print_price

    lea rdi, [rip + list]        # qsort(list, 6, 4, compare)
    mov rsi, 6
    mov rdx, 4
    lea rcx, [rip + compare]
    call qsort

    mov rbx, 0                   # print the six items
next_item:
    lea rdi, [rip + item_format]
    lea rsi, [rip + list]
    mov esi, [rsi + rbx*4]
    mov eax, 0
    call printf
    add rbx, 1
    cmp rbx, 6
    jl next_item

    mov eax, 0                   # main returns 0, the exit status
    pop rbx
    ret

# print_price: prints the drink and its price
print_price:
    sub rsp, 8
    lea rdi, [rip + price_format]
    lea rsi, [rip + drink]
    movsd xmm0, [rip + price]    # a decimal goes in xmm0
    mov eax, 1                   # one argument is in an xmm register
    call printf                  # @print-call
    add rsp, 8
    ret

# compare(a, b): addresses of two 4-byte integers in rdi and rsi; returns a
# negative number, 0 or a positive number in eax
compare:
    mov ecx, [rdi]               # @compare
    cmp ecx, [rsi]
    jl comes_first
    jg comes_later
    mov eax, 0
    ret
comes_first:
    mov eax, -1
    ret
comes_later:
    mov eax, 1
    ret

.section .note.GNU-stack,"",@progbits    # tells the linker: no code on the stack
