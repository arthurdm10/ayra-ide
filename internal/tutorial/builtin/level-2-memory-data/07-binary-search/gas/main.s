# Practice: find a number in a sorted list by halving the list.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
list1:
    .long 6
list2:
    .long 1, 3, 4, 6, 8, 9, 11
list3:
    .long 1, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377, 634
list4:
    .long 1, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377
list5:
    .long 1, 2
list6:
    .long 11638, 18389, 21454, 29416, 32039

.balign 8
lists:                           # a record per list: address, item count
    .quad list5, 0               # list 0 is empty
    .quad list1, 1
    .quad list2, 7
    .quad list3, 13
    .quad list4, 12
    .quad list5, 2
    .quad list6, 5

.section .text
.global _start

_start:
    GET_DEC rax                  # which list, 0 to 6
    GET_DEC rdx                  # the number to look for
    cmp rax, 6
    ja exit                      # there is no such list
    shl rax, 4                   # a record is 16 bytes
    lea rcx, [rip + lists]
    mov rdi, [rcx + rax]
    mov rsi, [rcx + rax + 8]
    call find
    PRINT_DEC rax
    NEWLINE

exit:
    mov rdi, 0
    mov rax, 60
    syscall

# find(p, n, value): address of a sorted list of 4-byte integers in rdi,
# item count in rsi, value in edx; the index of value in rax, or -1
find:
    mov rax, 0                   # replace this line with your code  @find
    ret
