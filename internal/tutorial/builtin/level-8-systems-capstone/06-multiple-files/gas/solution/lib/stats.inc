.ifndef STATS_INC
.equ STATS_INC, 1

# Three functions over an array of signed 64-bit numbers. Each one takes
#   rdi = the array
#   rsi = how many numbers, at least 1
# returns its result in rax and changes rcx. rdi and rsi stay as they were.

# total: the sum.
total:
    xor     eax, eax
    xor     ecx, ecx
.Ltotal_next:
    add     rax, [rdi + rcx*8]
    inc     rcx
    cmp     rcx, rsi
    jl      .Ltotal_next
    ret

# largest: the largest number.
largest:
    mov     rax, [rdi]
    mov     ecx, 1
.Llargest_next:
    cmp     rcx, rsi
    jge     .Llargest_done
    cmp     [rdi + rcx*8], rax
    cmovg   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .Llargest_next
.Llargest_done:
    ret

# smallest: the smallest number.
smallest:
    mov     rax, [rdi]
    mov     ecx, 1
.Lsmallest_next:
    cmp     rcx, rsi
    jge     .Lsmallest_done
    cmp     [rdi + rcx*8], rax
    cmovl   rax, [rdi + rcx*8]
    inc     rcx
    jmp     .Lsmallest_next
.Lsmallest_done:
    ret

.endif
