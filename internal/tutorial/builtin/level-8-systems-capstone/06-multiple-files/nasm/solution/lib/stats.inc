%ifndef STATS_INC
%define STATS_INC

; Three functions over an array of signed 64-bit numbers. Each one takes
;   rdi = the array
;   rsi = how many numbers, at least 1
; returns its result in rax and changes rcx. rdi and rsi stay as they were.

; total: the sum.
total:
    xor     eax, eax
    xor     ecx, ecx
.next:
    add     rax, [rdi + rcx*8]
    inc     rcx
    cmp     rcx, rsi
    jl      .next
    ret

; largest: the largest number.
largest:
    mov     rax, [rdi]
    mov     ecx, 1
.next:
    cmp     rcx, rsi
    jge     .done
    cmp     [rdi + rcx*8], rax
    cmovg   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .next
.done:
    ret

; smallest: the smallest number.
smallest:
    mov     rax, [rdi]
    mov     ecx, 1
.next:
    cmp     rcx, rsi
    jge     .done
    cmp     [rdi + rcx*8], rax
    cmovl   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .next
.done:
    ret

%endif
