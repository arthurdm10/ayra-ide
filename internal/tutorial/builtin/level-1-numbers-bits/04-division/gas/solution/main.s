# Lesson 4: count full boxes, then split seconds into minutes and seconds.
.intel_syntax noprefix
.include "io64.s"            # PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov rdi, 100             # 100 eggs, 12 to a box
    mov rsi, 12
    call full_boxes
    PRINT_DEC rax
    NEWLINE
    mov rdi, 90              # 90 rolls, 4 to a bag
    mov rsi, 4
    call full_boxes
    PRINT_DEC rax
    NEWLINE

    mov rdi, 754
    call split_time
    PRINT_DEC rax            # minutes
    NEWLINE
    PRINT_DEC rdx            # seconds
    NEWLINE
    mov rdi, 59
    call split_time
    PRINT_DEC rax
    NEWLINE
    PRINT_DEC rdx
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# full_boxes(items, size): items in rdi, box size in rsi, result in rax
full_boxes:
    mov rax, rdi
    mov rdx, 0
    div rsi                  # @box-div
    ret                      # @boxes-done

# split_time(t): seconds in rdi; minutes in rax and the seconds left in rdx
split_time:
    mov rax, rdi             # @split
    mov rdx, 0
    mov rcx, 60
    div rcx
    ret
