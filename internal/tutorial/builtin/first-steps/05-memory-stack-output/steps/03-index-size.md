You should be paused on the line that puts 1 in rcx. Step over it. The next line uses the longest form an address can take:

```asm
    mov rax, [rbx + rcx*8 + 16]
```

That is a base register, plus an index register times a scale, plus a constant. The scale can be 1, 2, 4 or 8, to match the size of the items. You can leave out the parts you don't need, as the earlier lines did. Here rbx is still the address of numbers and rcx is 1. Work out how many bytes past numbers the address is, then which integer sits there.

The line after it is a store:

```asm gas
mov byte ptr [rip + value], 0xff
```

```asm nasm
mov byte [rel value], 0xff
```

When one operand is a register, its size says how many bytes to move: rax means 8 and al means 1. This line has only an address and a constant, and neither has a size. You have to state it, {{gas:with byte ptr for 1 byte or qword ptr for 8. If you leave it out, the assembler reports an ambiguous operand size.}}{{nasm:with byte for 1 byte or qword for 8. If you leave it out, NASM 2 reports that the operation size is not specified. NASM 3 may choose 1 byte without a word, so always write the size.}}

Before the store, value holds 0x1234, which is laid out like this, with offsets counted from the label:

```text
offset   +0 +1 +2 +3 +4 +5 +6 +7
byte     34 12 00 00 00 00 00 00
```

Storing the lowest byte first is called little-endian order, and x86-64 always does it. One byte is about to change. The prediction asks for all eight bytes read back as one number, so type it in hexadecimal.

Be careful with the size of a store. A {{gas:qword ptr}}{{nasm:qword}} store to a one-byte variable also overwrites the seven bytes after it, usually without a crash.
