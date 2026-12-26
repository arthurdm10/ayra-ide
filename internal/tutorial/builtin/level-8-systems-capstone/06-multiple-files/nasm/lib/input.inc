%ifndef INPUT_INC
%define INPUT_INC
%include "io64.inc"             ; GET_DEC

; read_list: reads a count, then that many numbers into the array at rdi.
; Returns the count in rax. Changes rcx and rdx.
read_list:
    GET_DEC rcx
    xor     eax, eax
.next:
    cmp     rax, rcx
    jge     .done
    GET_DEC rdx
    mov     [rdi + rax*8], rdx
    inc     rax
    jmp     .next
.done:
    ret

%endif
