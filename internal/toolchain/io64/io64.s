# ASM-IDE bundled zero-libc Linux x86-64 I/O macros (GAS Intel syntax).
# Original implementation — MIT License (repository-owned).
# Expects `.intel_syntax noprefix`.
#
# Macros:
#   PRINT_DEC reg      - print signed 64-bit decimal value of reg to stdout
#   PRINT_HEX reg      - print 0x-prefixed 16-digit uppercase hex value of reg
#   PRINT_STRING label - print NUL-terminated string at label to stdout
#   GET_DEC reg        - read signed 64-bit decimal integer from stdin into reg
#   NEWLINE            - print '\n' to stdout
#
# All PRINT_* macros and NEWLINE preserve all GPRs and the arithmetic flags.
# GET_DEC preserves them too, except its destination register.
#
# The flags are kept with lahf and seto and put back with add and sahf. A
# debugger that steps over pushfq or popfq leaves the trap flag set, and then
# Continue stops after every instruction.
# rsp moves by 16 before each call, so an aligned stack stays aligned.

.ifndef _ASMIDE_IO64_IMPL
.set _ASMIDE_IO64_IMPL, 1

.pushsection .text

__asmide_write_all:
.Lasmide_write_loop:
    test rdx, rdx
    jz .Lasmide_write_done
    mov eax, 1
    mov edi, 1
    syscall
    test rax, rax
    jle .Lasmide_write_done
    add rsi, rax
    sub rdx, rax
    jmp .Lasmide_write_loop
.Lasmide_write_done:
    ret

__asmide_newline:
    push rax
    lahf
    seto al
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r11
    sub rsp, 16
    mov byte ptr [rsp], 10
    mov rsi, rsp
    mov edx, 1
    call __asmide_write_all
    add rsp, 16
    pop r11
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    add al, 127
    sahf
    pop rax
    ret

__asmide_print_dec:
    push rax
    lahf
    seto al
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rax, [rsp + 96]
    sub rsp, 40
    lea rsi, [rsp + 32]
    xor r8d, r8d
    test rax, rax
    jns .Lasmide_dec_conv
    mov r8d, 1
    neg rax
.Lasmide_dec_conv:
    mov ecx, 10
.Lasmide_dec_digits:
    xor edx, edx
    div rcx
    add dl, '0'
    dec rsi
    mov [rsi], dl
    test rax, rax
    jnz .Lasmide_dec_digits
    test r8d, r8d
    jz .Lasmide_dec_emit
    dec rsi
    mov byte ptr [rsi], '-'
.Lasmide_dec_emit:
    lea rdx, [rsp + 32]
    sub rdx, rsi
    call __asmide_write_all
    add rsp, 40
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    add al, 127
    sahf
    pop rax
    ret

__asmide_print_hex:
    push rax
    lahf
    seto al
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rax, [rsp + 96]
    sub rsp, 40
    mov byte ptr [rsp], '0'
    mov byte ptr [rsp + 1], 'x'
    lea rsi, [rsp + 18]
    mov ecx, 16
.Lasmide_hex_loop:
    mov edx, eax
    and edx, 15
    cmp dl, 10
    jb .Lasmide_hex_dig
    add dl, 'A' - 10
    jmp .Lasmide_hex_store
.Lasmide_hex_dig:
    add dl, '0'
.Lasmide_hex_store:
    dec rsi
    mov [rsi], dl
    shr rax, 4
    dec ecx
    jnz .Lasmide_hex_loop
    mov rsi, rsp
    mov edx, 18
    call __asmide_write_all
    add rsp, 40
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    add al, 127
    sahf
    pop rax
    ret

__asmide_print_str:
    push rax
    lahf
    seto al
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rsi, [rsp + 96]
    xor edx, edx
.Lasmide_str_len:
    cmp byte ptr [rsi + rdx], 0
    je .Lasmide_str_emit
    inc rdx
    jmp .Lasmide_str_len
.Lasmide_str_emit:
    sub rsp, 8
    call __asmide_write_all
    add rsp, 8
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    add al, 127
    sahf
    pop rax
    ret

__asmide_get_dec:
    push rax
    lahf
    seto al
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    sub rsp, 8
    xor r8d, r8d
    xor r9d, r9d
.Lasmide_get_ws:
    xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 1
    syscall
    cmp rax, 1
    jne .Lasmide_get_done
    movzx ecx, byte ptr [rsp]
    cmp cl, ' '
    je .Lasmide_get_ws
    cmp cl, 9
    je .Lasmide_get_ws
    cmp cl, 10
    je .Lasmide_get_ws
    cmp cl, 13
    je .Lasmide_get_ws
    cmp cl, '-'
    je .Lasmide_get_neg
    cmp cl, '+'
    je .Lasmide_get_next
    jmp .Lasmide_get_digit
.Lasmide_get_neg:
    mov r8d, 1
.Lasmide_get_next:
    xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 1
    syscall
    cmp rax, 1
    jne .Lasmide_get_done
    movzx ecx, byte ptr [rsp]
.Lasmide_get_digit:
    cmp cl, '0'
    jb .Lasmide_get_done
    cmp cl, '9'
    ja .Lasmide_get_done
    sub cl, '0'
    imul r9, r9, 10
    movzx rcx, cl
    add r9, rcx
    jmp .Lasmide_get_next
.Lasmide_get_done:
    test r8d, r8d
    jz .Lasmide_get_store
    neg r9
.Lasmide_get_store:
    add rsp, 8
    mov [rsp + 88], r9
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    add al, 127
    sahf
    pop rax
    ret

.popsection

.macro PRINT_DEC reg
    push \reg
    lea rsp, [rsp - 8]
    call __asmide_print_dec
    lea rsp, [rsp + 16]
.endm

.macro PRINT_HEX reg
    push \reg
    lea rsp, [rsp - 8]
    call __asmide_print_hex
    lea rsp, [rsp + 16]
.endm

.macro PRINT_STRING label
    push rax
    lea rax, [rip + \label]
    xchg rax, [rsp]
    lea rsp, [rsp - 8]
    call __asmide_print_str
    lea rsp, [rsp + 16]
.endm

.macro GET_DEC reg
    lea rsp, [rsp - 16]
    call __asmide_get_dec
    pop \reg
    lea rsp, [rsp + 8]
.endm

.macro NEWLINE
    call __asmide_newline
.endm

.endif
