; Practice: how old are you on another planet?
default rel
%include "io64.inc"              ; GET_DEC, PRINT_DEC and NEWLINE

section .rodata
align 8, db 0
hundred:
    dq 100.0
years:                           ; one trip around the sun, in Earth years
    dq 0.2408467                 ; 0 Mercury
    dq 0.61519726                ; 1 Venus
    dq 1.0                       ; 2 Earth
    dq 1.8808158                 ; 3 Mars
    dq 11.862615                 ; 4 Jupiter
    dq 29.447498                 ; 5 Saturn
    dq 84.016846                 ; 6 Uranus
    dq 164.79132                 ; 7 Neptune

section .text
global _start

_start:
    GET_DEC rdi                  ; the planet, 0 to 7
    GET_DEC rsi                  ; the age in seconds
    call age
    mulsd xmm0, [rel hundred]
    cvtsd2si rax, xmm0
    PRINT_DEC rax                ; the age in hundredths of a year
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

; age(planet, seconds): number of the planet in rdi, seconds in rsi;
; the age in years of that planet in xmm0, or -1.0 if there is no such planet
age:
    pxor xmm0, xmm0              ; replace this line with your code  @age
    ret
