.ifndef INPUT_INC
.equ INPUT_INC, 1
.include "io64.s"               # GET_DEC

# read_list: reads a count, then that many numbers into the array at rdi.
# Returns the count in rax. Changes rcx and rdx.
read_list:
    GET_DEC rcx
    xor     eax, eax
.Lread_list_next:
    cmp     rax, rcx
    jge     .Lread_list_done
    GET_DEC rdx
    mov     [rdi + rax*8], rdx
    inc     rax
    jmp     .Lread_list_next
.Lread_list_done:
    ret

.endif
