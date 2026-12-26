; Lesson 1: a list that grows with malloc, and a table that mmap makes room for.
default rel

section .rodata
number_format:
    db "%ld", 0
line_format:
    db "%ld %ld", 10, 0
returned:
    db "memory returned: yes", 10, 0
kept:
    db "memory returned: no", 10, 0
no_totals:
    db "no totals", 10, 0
no_memory:
    db "out of memory", 10, 0

section .bss
alignb 8
number:
    resb 8

section .text
global main
extern scanf
extern printf
extern malloc
extern free

; main reads a number and follows it to 1: half of an even number, 3 times an
; odd one plus 1. It prints every number with the total so far.
main:
    push rbx                     ; the list
    push r12                     ; how many numbers are in it
    push r13                     ; how many fit, later the bytes of the table
    push r14                     ; the table of totals
    push r15                     ; the current number

    lea rdi, [rel number_format]
    lea rsi, [rel number]        ; scanf stores the number at this address
    mov eax, 0
    call scanf
    mov r15, [rel number]

    mov rdi, 8                   ; start with room for one number
    call malloc
    mov rbx, rax
    cmp rbx, 0
    je out_of_memory
    mov r12, 0
    mov r13, 1
    cmp r15, 1
    jl collected
collect:
    cmp r12, r13
    jl add_number
    mov rdi, rbx                 ; the list is full
    mov rsi, r12
    call grow
    mov rbx, rax                 ; @grown
    cmp rbx, 0
    je out_of_memory
    shl r13, 1
add_number:
    mov [rbx + r12*8], r15
    add r12, 1
    cmp r15, 1
    je collected
    test r15, 1
    jz even
    imul r15, r15, 3
    add r15, 1
    jmp collect
even:
    shr r15, 1
    jmp collect

collected:
    mov r13, r12                 ; now the length of the table is known
    shl r13, 3
    mov rdi, r13
    call get_memory
    mov r14, rax                 ; @table
    cmp r14, 0
    je print_no_totals

    mov rcx, 0
    mov rdx, 0
next_total:
    add rdx, [rbx + rcx*8]
    mov [r14 + rcx*8], rdx       ; @store-total
    add rcx, 1
    cmp rcx, r12
    jl next_total

    mov r15, 0
next_line:
    lea rdi, [rel line_format]
    mov rsi, [rbx + r15*8]
    mov rdx, [r14 + r15*8]
    mov eax, 0
    call printf
    add r15, 1
    cmp r15, r12
    jl next_line

    mov rdi, r14
    mov rsi, r13
    call give_back

    mov rax, 201                 ; time: Linux stores the time at this address,
    lea rdi, [r14 + r13 - 8]     ; which fails if the memory is gone
    syscall
    lea rdi, [rel returned]
    cmp rax, 0
    jl print_last
    lea rdi, [rel kept]
    jmp print_last
print_no_totals:
    lea rdi, [rel no_totals]
print_last:
    mov eax, 0
    call printf

    mov rdi, rbx
    call free
    mov eax, 0
leave_main:
    pop r15
    pop r14
    pop r13
    pop r12
    pop rbx
    ret
out_of_memory:
    lea rdi, [rel no_memory]
    mov eax, 0
    call printf
    mov eax, 1
    jmp leave_main

; get_memory(bytes): returns the address of new memory from mmap, or 0 if
; there is none
get_memory:
    mov rsi, rdi                 ; @get-memory
    mov rax, 9
    mov rdi, 0
    mov rdx, 3
    mov r10, 0x22
    mov r8, -1
    mov r9, 0
    syscall
    cmp rax, 0
    jge got_memory
    mov rax, 0
got_memory:
    ret

; give_back(address, bytes): returns memory from get_memory to Linux
give_back:
    mov rax, 11                  ; @give-back
    syscall
    ret

; grow(list, count): moves a full list of 8-byte numbers to a new place with
; room for twice as many, and returns the new address, or 0 if there is no room
grow:
    push rbx
    push r12
    sub rsp, 8
    mov rbx, rdi                 ; the old list
    mov r12, rsi                 ; how many numbers are in it
    mov rdi, rsi                 ; twice as many, 8 bytes each
    shl rdi, 4
    call malloc                  ; @grow-malloc
    cmp rax, 0
    je grow_done
    mov rcx, 0                   ; copy the numbers  @copy
copy:
    mov rdx, [rbx + rcx*8]
    mov [rax + rcx*8], rdx
    add rcx, 1
    cmp rcx, r12
    jl copy
    mov rdi, rbx                 ; free the old list, but keep the new address
    mov rbx, rax
    call free
    mov rax, rbx
grow_done:
    add rsp, 8
    pop r12
    pop rbx
    ret

section .note.GNU-stack noalloc noexec nowrite progbits ; tells the linker: no code on the stack
