# Lesson 2: how much of one window is covered by another.
.intel_syntax noprefix

.section .rodata
input_format:
    .asciz "%ld %ld %ld %ld"
report_format:
    .asciz "%ld x %ld and %ld x %ld share %ld x %ld, %.1f%%\n"
bad_input:
    .asciz "eight numbers, please\n"
.balign 8
hundred:
    .double 100.0

.section .bss
.balign 8
first:                           # x, y, width and height, 8 bytes each
    .skip 32
second:
    .skip 32

.section .text
.global main

main:
    sub rsp, 8
    lea rdi, [rip + first]
    call read_window
    cmp eax, 4                   # scanf returns how many numbers it stored
    jne wrong_input
    lea rdi, [rip + second]
    call read_window
    cmp eax, 4
    jne wrong_input

    # overlap(x1, y1, width1, height1, x2, y2, width2, height2)
    lea r10, [rip + first]
    lea r11, [rip + second]
    mov rdi, [r10]
    mov rsi, [r10 + 8]
    mov rdx, [r10 + 16]
    mov rcx, [r10 + 24]
    mov r8, [r11]
    mov r9, [r11 + 8]
    push qword ptr [r11 + 24]              # height2, the eighth argument
    push qword ptr [r11 + 16]              # width2, the seventh
    call overlap
    add rsp, 16                  # @overlap-done

    mov rdi, rax
    mov rsi, rdx
    call report
    mov eax, 0
    add rsp, 8
    ret
wrong_input:
    lea rdi, [rip + bad_input]
    mov eax, 0
    call printf
    mov eax, 1
    add rsp, 8
    ret

# read_window(address): reads four numbers with scanf and stores them there
read_window:
    sub rsp, 8
    mov rsi, rdi
    lea rdx, [rdi + 8]
    lea rcx, [rdi + 16]
    lea r8, [rdi + 24]
    lea rdi, [rip + input_format]
    mov eax, 0
    call scanf
    add rsp, 8
    ret

# report(width, height): prints both sizes, the shared part and how much of the
# first window that is
report:
    push rbx
    lea r10, [rip + first]
    lea r11, [rip + second]
    mov rax, rdi                 # 100 * shared area / area of the first window
    imul rax, rsi
    cvtsi2sd xmm0, rax
    mulsd xmm0, [rip + hundred]
    mov rax, [r10 + 16]
    imul rax, [r10 + 24]
    cvtsi2sd xmm1, rax
    divsd xmm0, xmm1

    mov r9, rdi                  # the shared width is the sixth argument
    mov rbx, rsi                 # the shared height is the seventh
    lea rdi, [rip + report_format]
    mov rsi, [r10 + 16]
    mov rdx, [r10 + 24]
    mov rcx, [r11 + 16]
    mov r8, [r11 + 24]
    mov eax, 1                   # one argument is in an xmm register
    sub rsp, 8
    push rbx                     # @push-height
    call printf                  # @print-call
    add rsp, 16                  # @clean-up
    pop rbx
    ret

# overlap(x1, y1, width1, height1, x2, y2, width2, height2): returns the width
# of the shared part in rax and its height in rdx, or 0 and 0 if there is none
overlap:
    push rbp
    mov rbp, rsp
    add rdx, rdi                 # right edge of the first window  @overlap
    add rcx, rsi                 # its bottom edge
    mov r10, [rbp + 16]          # width of the second window
    add r10, r8                  # its right edge
    mov r11, [rbp + 24]          # height of the second window
    add r11, r9                  # its bottom edge

    cmp r10, rdx                 # the smaller right edge, in r10
    cmovg r10, rdx
    cmp r11, rcx                 # the smaller bottom edge, in r11
    cmovg r11, rcx
    cmp rdi, r8                  # the larger left edge, in rdi
    cmovl rdi, r8
    cmp rsi, r9                  # the larger top edge, in rsi
    cmovl rsi, r9

    mov rax, r10                 # shared width
    sub rax, rdi
    jle nothing_shared
    mov rdx, r11                 # shared height
    sub rdx, rsi
    jle nothing_shared
    pop rbp
    ret
nothing_shared:
    mov rax, 0
    mov rdx, 0
    pop rbp
    ret

.section .note.GNU-stack,"",@progbits    # tells the linker: no code on the stack
