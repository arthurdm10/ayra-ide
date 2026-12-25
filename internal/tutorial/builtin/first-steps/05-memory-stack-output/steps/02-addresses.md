Square brackets in an operand mean memory. Whatever is inside them is worked out as an address. These are the first three instructions of explore.s:

```asm gas
    lea rbx, [rip + numbers]
    mov rax, [rbx + 8]
    lea rdx, [rbx + 8]
```

```asm nasm
    lea rbx, [rel numbers]
    mov rax, [rbx + 8]
    lea rdx, [rbx + 8]
```

A mov with brackets goes to that address. With the brackets on the right it loads from memory into a register, and with the brackets on the left it stores a register into memory. A mov can have only one memory operand, so copying from memory to memory takes two movs and a register in between.

The instruction lea, load effective address, does the same address calculation but puts the address itself in the register. It does not read memory. In C, with a pointer p to long in rbx, the last two lines are:

```c
rax = p[1];
rdx = (long)&p[1];
```

{{gas:The form [rip + numbers] is how 64-bit code names its own data.}}{{nasm:The form [rel numbers] is how 64-bit code names its own data. rel is short for "relative to rip", the register with the address of the next instruction. The line default rel at the top of the file makes this the normal case, so [numbers] would mean the same.}} You don't add anything up yourself: the assembler and linker work out how far numbers is from the next instruction, and the processor adds that distance to rip. The distance stays the same wherever the program is loaded, and it fits in 4 bytes where a full address needs 8.

With explore.s as the active tab, press F5, then F10 once to run the first lea. Answer the prediction on each of the next two lines before you press F10. If you go too far, Ctrl+Shift+F5 starts again from the top.

To see the data itself, type numbers in the Memory panel. Each integer takes eight bytes, and the lowest byte comes first, so 10 appears as 0a followed by seven zeros.
