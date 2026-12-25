# Practice: keep the numbers that pass a test, and discard them.
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC, PRINT_STRING, NEWLINE

.section .rodata
space:
    .asciz " "
.balign 8
tests:                           # the address of each test function
    .quad always, never, is_even, is_odd

.section .bss
list:
    .skip 80                     # room for ten numbers
copy:
    .skip 80

.section .text
.global _start

_start:
    GET_DEC rbx                  # which test, 0 to 3
    GET_DEC r12                  # how many numbers, 0 to 10
    cmp rbx, 3
    ja exit
    cmp r12, 10
    ja exit
    lea rcx, [rip + tests]
    mov rbx, [rcx + rbx*8]       # the address of the test
    mov r13, 0
read_next:
    cmp r13, r12
    je read_done
    GET_DEC rax
    lea rcx, [rip + list]
    mov [rcx + r13*8], rax
    lea rcx, [rip + copy]
    mov [rcx + r13*8], rax
    add r13, 1
    jmp read_next
read_done:

    lea rdi, [rip + list]
    mov rsi, r12
    mov rdx, rbx
    call keep
    lea rdi, [rip + list]
    mov rsi, rax
    call print_list

    lea rdi, [rip + copy]
    mov rsi, r12
    mov rdx, rbx
    call discard
    lea rdi, [rip + copy]
    mov rsi, rax
    call print_list

exit:
    mov rdi, 0
    mov rax, 60
    syscall

# keep(p, n, test): address of 8-byte numbers in rdi, how many in rsi, the
# address of a test in rdx. Moves the numbers that pass to the front of the
# list, in order, and returns how many there are in rax.
keep:
    push rbx                     # @keep
    push r12
    push r13
    push r14
    push r15
    mov rbx, rdi                 # the next number to look at
    mov r12, rsi                 # how many are left
    mov r13, rdx                 # the test
    mov r14, rdi                 # where the next one goes
    mov r15, 0                   # how many went there
keep_next:
    cmp r12, 0
    je keep_done
    mov rdi, [rbx]
    call r13
    cmp rax, 1
    jne keep_skip
    mov rax, [rbx]
    mov [r14], rax
    add r14, 8
    add r15, 1
keep_skip:
    add rbx, 8
    sub r12, 1
    jmp keep_next
keep_done:
    mov rax, r15
    pop r15
    pop r14
    pop r13
    pop r12
    pop rbx
    ret

# discard(p, n, test): the same for the numbers that do not pass
discard:
    push rbx                     # @discard
    push r12
    push r13
    push r14
    push r15
    mov rbx, rdi                 # the next number to look at
    mov r12, rsi                 # how many are left
    mov r13, rdx                 # the test
    mov r14, rdi                 # where the next one goes
    mov r15, 0                   # how many went there
discard_next:
    cmp r12, 0
    je discard_done
    mov rdi, [rbx]
    call r13
    cmp rax, 0
    jne discard_skip
    mov rax, [rbx]
    mov [r14], rax
    add r14, 8
    add r15, 1
discard_skip:
    add rbx, 8
    sub r12, 1
    jmp discard_next
discard_done:
    mov rax, r15
    pop r15
    pop r14
    pop r13
    pop r12
    pop rbx
    ret

# The tests get a number in rdi and return 1 (pass) or 0 in rax. They change
# other registers too, as a function is allowed to.
always:
    mov rax, 1
    jmp spoil
never:
    mov rax, 0
    jmp spoil
is_even:
    mov rax, rdi
    and rax, 1
    xor rax, 1
    jmp spoil
is_odd:
    mov rax, rdi
    and rax, 1
spoil:
    mov rcx, -1
    mov rdx, -1
    mov rsi, -1
    mov rdi, -1
    mov r8, -1
    mov r9, -1
    mov r10, -1
    mov r11, -1
    ret

# print_list(p, n): prints n numbers on one line
print_list:
    push rbx
    mov rbx, 0
print_next:
    cmp rbx, rsi
    je print_done
    cmp rbx, 0
    je print_number
    PRINT_STRING space
print_number:
    mov rax, [rdi + rbx*8]
    PRINT_DEC rax
    add rbx, 1
    jmp print_next
print_done:
    NEWLINE
    pop rbx
    ret
