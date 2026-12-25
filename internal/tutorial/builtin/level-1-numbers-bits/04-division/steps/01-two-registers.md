Division is the odd one out among the arithmetic instructions. You write a single operand, the number to divide by, and the rest is done with rax and rdx:

```asm
    div rcx
```

```text
before  rdx:rax  what to divide
after   rax      the quotient
        rdx      the remainder
```

The notation rdx:rax means one 128-bit number, with rdx as the upper half. This matches multiplication, where the product of two 64-bit numbers can need 128 bits.

Most of the time your number fits in 64 bits, so it goes in rax and the upper half has to be 0. The processor doesn't assume that. It uses whatever is in rdx, which makes this line part of nearly every unsigned division:

```asm
    mov rdx, 0
```

The operand must be a register or memory. If you write div 60, the assembler reports an {{gas:operand type mismatch}}{{nasm:invalid combination of opcode and operands}}, so put the 60 in a register first. With a 32-bit operand such as ecx, everything is half the size and the pair is edx:eax.
