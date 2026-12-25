; Practice: find a number in a sorted list by halving the list.
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC and NEWLINE

section .rodata
list1:
    dd 6
list2:
    dd 1, 3, 4, 6, 8, 9, 11
list3:
    dd 1, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377, 634
list4:
    dd 1, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233, 377
list5:
    dd 1, 2
list6:
    dd 11638, 18389, 21454, 29416, 32039

align 8, db 0
lists:                           ; a record per list: address, item count
    dq list5, 0                  ; list 0 is empty
    dq list1, 1
    dq list2, 7
    dq list3, 13
    dq list4, 12
    dq list5, 2
    dq list6, 5

section .text
global _start

_start:
    GET_DEC rax                  ; which list, 0 to 6
    GET_DEC rdx                  ; the number to look for
    cmp rax, 6
    ja exit                      ; there is no such list
    shl rax, 4                   ; a record is 16 bytes
    lea rcx, [rel lists]
    mov rdi, [rcx + rax]
    mov rsi, [rcx + rax + 8]
    call find
    PRINT_DEC rax
    NEWLINE

exit:
    mov rdi, 0
    mov rax, 60
    syscall

; find(p, n, value): address of a sorted list of 4-byte integers in rdi,
; item count in rsi, value in edx; the index of value in rax, or -1
find:
    mov rcx, 0                   ; first index still in play  @find
    sub rsi, 1                   ; last index still in play
look:
    cmp rcx, rsi
    jg not_found
    lea rax, [rcx + rsi]
    shr rax, 1                   ; the middle
    cmp edx, [rdi + rax*4]
    je found
    jl go_left
    lea rcx, [rax + 1]           ; value is larger: drop the left half
    jmp look
go_left:
    lea rsi, [rax - 1]           ; value is smaller: drop the right half
    jmp look
not_found:
    mov rax, -1
found:
    ret
