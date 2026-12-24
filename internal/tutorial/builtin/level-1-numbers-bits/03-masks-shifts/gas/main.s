# Lesson 3: take a packed time and a packed color apart.
.intel_syntax noprefix
.include "io64.s"            # PRINT_DEC and NEWLINE

.section .text
.global _start

_start:
    mov edi, 0x74aa          # 14:37:20, packed into 16 bits
    call minutes
    PRINT_DEC rax
    NEWLINE

    mov edi, 0xccff8c1a      # an orange: opacity, red, green, blue
    call red
    PRINT_DEC rax
    NEWLINE
    mov edi, 0xccff8c1a
    call green
    PRINT_DEC rax
    NEWLINE
    mov edi, 0xccff8c1a
    call blue
    PRINT_DEC rax
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# minutes(t): the minutes field of a packed time in edi, result in eax
minutes:
    mov eax, edi
    and eax, 0b111111        # @mask
    shr eax, 5               # @shift
    ret                      # @minutes-done

# red(c), green(c), blue(c): one channel of the color in edi, result in eax
red:
    mov eax, 0               # replace this line with your code  @red
    ret
green:
    mov eax, 0               # replace this line with your code  @green
    ret
blue:
    mov eax, 0               # replace this line with your code  @blue
    ret
