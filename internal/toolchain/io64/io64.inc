; Ayra IDE bundled zero-libc Linux x86-64 I/O macros (NASM syntax).
; SPDX-License-Identifier: 0BSD (free to use in your own programs)
;
; Macros:
;   PRINT_DEC reg      - print signed 64-bit decimal value of reg to stdout
;   PRINT_HEX reg      - print 0x-prefixed 16-digit uppercase hex value of reg
;   PRINT_STRING label - print NUL-terminated string at label to stdout
;   GET_DEC reg        - read signed 64-bit decimal integer from stdin into reg
;   NEWLINE            - print '\n' to stdout
;
; All PRINT_* macros and NEWLINE preserve all GPRs and the arithmetic flags.
; GET_DEC preserves them too, except its destination register.
;
; The flags are read with pushfq and put back with ordinary arithmetic. A debugger
; that steps over popfq leaves the trap flag set, and then Continue stops after
; every instruction; lahf and sahf cannot be recorded for stepping backward.
; rsp moves by 16 before each call, so an aligned stack stays aligned.

%ifndef _AYRA_IO64_INC
%define _AYRA_IO64_INC

[section .text]

__ayra_write_all:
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

; The end of every routine: puts back the arithmetic flags of the pushfq image at
; [rsp], then rax, and returns to the user's program. Each flag comes from an
; instruction that leaves the others alone or runs before them.
__ayra_restore:
    push rcx
    push rdx
    mov eax, [rsp + 16]
    mov edx, eax
    shr edx, 1
    and edx, 8                  ; dl = 8 if AF: adding it carries out of bit 3
    mov ecx, eax
    sar cl, 1
    and cl, 0xc2
    xor cl, 2                   ; cl = a byte with this SF and PF
    sub cl, dl
    and eax, 0x801
    neg al
    shl ah, 4
    xor al, ah                  ; bit 0 = CF, bit 7 = CF ^ OF
    and qword [rsp + 16], 0x40  ; ZF
    add cl, dl                  ; SF, PF, AF
    ror al, 1                   ; CF, OF
    mov eax, 0x40
    mov edx, 0
    cmpxchg8b [rsp + 16]        ; ZF: is the image's ZF bit set?
    pop rdx
    pop rcx
    lea rsp, [rsp + 8]
    pop rax
    ret

__ayra_newline:
    push rax
    pushfq
    push rcx
    push rdx
    push rsi
    push rdi
    push r11
    sub rsp, 16
    mov byte [rsp], 10
    mov rsi, rsp
    mov edx, 1
    call __ayra_write_all
    add rsp, 16
    pop r11
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    jmp __ayra_restore

__ayra_print_dec:
    push rax
    pushfq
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
    call __ayra_write_all
    add rsp, 40
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    jmp __ayra_restore

__ayra_print_hex:
    push rax
    pushfq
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
    call __ayra_write_all
    add rsp, 40
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    jmp __ayra_restore

__ayra_print_str:
    push rax
    pushfq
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
.lenloop:
    cmp byte [rsi + rdx], 0
    je .emit
    inc rdx
    jmp .lenloop
.emit:
    sub rsp, 8
    call __ayra_write_all
    add rsp, 8
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    jmp __ayra_restore

__ayra_get_dec:
    push rax
    pushfq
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
    mov [rsp + 88], r9
    pop r11
    pop r10
    pop r9
    pop r8
    pop rdi
    pop rsi
    pop rdx
    pop rcx
    jmp __ayra_restore

__SECT__

; .nolist gives the code of a macro the line that uses it. Without it, that code
; belongs to this file, and a debugger cannot stop on the line.

%macro PRINT_DEC 1.nolist
    push %1
    lea rsp, [rsp - 8]
    call __ayra_print_dec
    lea rsp, [rsp + 16]
%endmacro

%macro PRINT_HEX 1.nolist
    push %1
    lea rsp, [rsp - 8]
    call __ayra_print_hex
    lea rsp, [rsp + 16]
%endmacro

%macro PRINT_STRING 1.nolist
    push rax
    lea rax, [rel %1]
    xchg rax, [rsp]
    lea rsp, [rsp - 8]
    call __ayra_print_str
    lea rsp, [rsp + 16]
%endmacro

%macro GET_DEC 1.nolist
    lea rsp, [rsp - 16]
    call __ayra_get_dec
    pop %1
    lea rsp, [rsp + 8]
%endmacro

%macro NEWLINE 0.nolist
    call __ayra_newline
%endmacro

%endif
