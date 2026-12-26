# A museum counts the visitors at its door. Read the number of door events so
# far today (up to 240) and print the most visitors that were inside at once.
.intel_syntax noprefix
.include "io64.s"                   # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
changes:                            # visitors in or out; repeats every 8 events
    .byte 3, -1, 2, 1, -2, 4, -1, 0

.section .text
.global _start

_start:
    GET_DEC rbx                     # the number of events
    lea rsi, [rip + changes]
    xor r12d, r12d                  # the event
    xor r13d, r13d                  # visitors inside now: never above 255
    xor r14d, r14d                  # the most inside so far
next_event:
    cmp r12, rbx
    jge report
    mov rax, r12                    # start of an event  @event
    and rax, 7
    add r13b, [rsi + rax]
    cmp r13b, r14b
    jle counted
    mov r14b, r13b
counted:
    inc r12                         # this event is done  @tally
    jmp next_event

report:
    PRINT_DEC r14
    NEWLINE
    mov rdi, 0
    mov rax, 60                     # exit
    syscall
