; ASM-IDE bundled zero-libc Linux x86-64 I/O macros (NASM syntax).
; Original implementation — MIT License (repository-owned).
;
; Macros:
;   PRINT_DEC reg      - print signed 64-bit decimal value of reg to stdout
;   PRINT_HEX reg      - print 0x-prefixed 16-digit uppercase hex value of reg
;   PRINT_STRING label - print NUL-terminated string at label to stdout
;   GET_DEC reg        - read signed 64-bit decimal integer from stdin into reg
;   NEWLINE            - print '\n' to stdout
;
; All PRINT_* macros and NEWLINE preserve all GPRs and RFLAGS.
; GET_DEC preserves all GPRs except its destination register, and RFLAGS.

%ifndef _ASMIDE_IO64_INC
%define _ASMIDE_IO64_INC

[section .text]

__asmide_write_all:
    ; rsi = buf, rdx = len; clobbers rax, rcx, rdi, rsi, rdx, r11
.loop:
    test rdx, rdx
    jz .done
    mov eax, 1
    mov edi, 1
    syscall
    test rax, rax
    jle .done
    add rsi, rax
    sub rdx, rax
    jmp .loop
.done:
    ret

__asmide_newline:
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r11
    sub rsp, 8
    mov byte [rsp], 10
    mov rsi, rsp
    mov edx, 1
    call __asmide_write_all
    add rsp, 8
    pop r11
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    ret

__asmide_print_dec:
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rax, [rsp + 88]
    sub rsp, 32
    lea rsi, [rsp + 32]
    xor r8d, r8d
    test rax, rax
    jns .convert
    mov r8d, 1
    neg rax
.convert:
    mov ecx, 10
.digits:
    xor edx, edx
    div rcx
    add dl, '0'
    dec rsi
    mov [rsi], dl
    test rax, rax
    jnz .digits
    test r8d, r8d
    jz .emit
    dec rsi
    mov byte [rsi], '-'
.emit:
    lea rdx, [rsp + 32]
    sub rdx, rsi
    call __asmide_write_all
    add rsp, 32
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    ret

__asmide_print_hex:
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rax, [rsp + 88]
    sub rsp, 32
    mov word [rsp], '0x'
    lea rsi, [rsp + 18]
    mov ecx, 16
.hexloop:
    mov edx, eax
    and edx, 15
    cmp dl, 10
    jb .isdig
    add dl, 'A' - 10
    jmp .store
.isdig:
    add dl, '0'
.store:
    dec rsi
    mov [rsi], dl
    shr rax, 4
    dec ecx
    jnz .hexloop
    mov rsi, rsp
    mov edx, 18
    call __asmide_write_all
    add rsp, 32
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    ret

__asmide_print_str:
    push rax
    push rcx
    push rdx
    push rsi
    push rdi
    push r8
    push r9
    push r10
    push r11
    mov rsi, [rsp + 80]
    xor edx, edx
.lenloop:
    cmp byte [rsi + rdx], 0
    je .emit
    inc rdx
    jmp .lenloop
.emit:
    call __asmide_write_all
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    ret

__asmide_get_dec:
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
    xor r8d, r8d          ; negative flag
    xor r9d, r9d          ; accumulator
.skip_ws:
    xor eax, eax          ; sys_read
    xor edi, edi          ; fd 0
    mov rsi, rsp
    mov edx, 1
    syscall
    cmp rax, 1
    jne .finish
    movzx ecx, byte [rsp]
    cmp cl, ' '
    je .skip_ws
    cmp cl, 9
    je .skip_ws
    cmp cl, 10
    je .skip_ws
    cmp cl, 13
    je .skip_ws
    cmp cl, '-'
    je .set_neg
    cmp cl, '+'
    je .next_digit
    jmp .check_digit
.set_neg:
    mov r8d, 1
.next_digit:
    xor eax, eax
    xor edi, edi
    mov rsi, rsp
    mov edx, 1
    syscall
    cmp rax, 1
    jne .finish
    movzx ecx, byte [rsp]
.check_digit:
    cmp cl, '0'
    jb .finish
    cmp cl, '9'
    ja .finish
    sub cl, '0'
    imul r9, r9, 10
    movzx rcx, cl
    add r9, rcx
    jmp .next_digit
.finish:
    test r8d, r8d
    jz .store
    neg r9
.store:
    add rsp, 8
    mov [rsp + 80], r9
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    pop rax
    ret

__SECT__

%macro PRINT_DEC 1
    push %1
    pushfq
    call __asmide_print_dec
    popfq
    lea rsp, [rsp + 8]
%endmacro

%macro PRINT_HEX 1
    push %1
    pushfq
    call __asmide_print_hex
    popfq
    lea rsp, [rsp + 8]
%endmacro

%macro PRINT_STRING 1
    pushfq
    push rax
    lea rax, [rel %1]
    xchg rax, [rsp]
    call __asmide_print_str
    add rsp, 8
    popfq
%endmacro

%macro GET_DEC 1
    pushfq
    sub rsp, 8
    call __asmide_get_dec
    pop %1
    popfq
%endmacro

%macro NEWLINE 0
    pushfq
    call __asmide_newline
    popfq
%endmacro

%endif
