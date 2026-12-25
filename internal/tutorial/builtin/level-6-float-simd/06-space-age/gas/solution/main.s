# Practice: how old are you on another planet?
.intel_syntax noprefix
.include "io64.s"                # GET_DEC, PRINT_DEC and NEWLINE

.section .rodata
.balign 8
hundred:
    .double 100.0
earth_year:
    .double 31557600.0           # in seconds
no_planet:
    .double -1.0
years:                           # one trip around the sun, in Earth years
    .double 0.2408467            # 0 Mercury
    .double 0.61519726           # 1 Venus
    .double 1.0                  # 2 Earth
    .double 1.8808158            # 3 Mars
    .double 11.862615            # 4 Jupiter
    .double 29.447498            # 5 Saturn
    .double 84.016846            # 6 Uranus
    .double 164.79132            # 7 Neptune

.section .text
.global _start

_start:
    GET_DEC rdi                  # the planet, 0 to 7
    GET_DEC rsi                  # the age in seconds
    call age
    mulsd xmm0, [rip + hundred]
    cvtsd2si rax, xmm0
    PRINT_DEC rax                # the age in hundredths of a year
    NEWLINE

    mov rdi, 0
    mov rax, 60
    syscall

# age(planet, seconds): number of the planet in rdi, seconds in rsi;
# the age in years of that planet in xmm0, or -1.0 if there is no such planet
age:
    movsd xmm0, [rip + no_planet]    # @age
    cmp rdi, 7
    ja age_done
    cvtsi2sd xmm0, rsi
    divsd xmm0, [rip + earth_year]
    lea rax, [rip + years]
    divsd xmm0, [rax + rdi*8]
age_done:
    ret
