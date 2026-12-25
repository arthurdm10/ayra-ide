A switch with many cases can be compiled to a list of comparisons. When the case numbers are close together, GCC often builds a table of addresses, one for each case:

```asm gas
cmp rdi, 4
ja other_code
jmp QWORD PTR [table + rdi*8]
```

```asm nasm
cmp rdi, 4
ja other_code
jmp qword [table + rdi*8]
```

Each address takes 8 bytes. The last line reads entry number rdi and jumps there. This is called a jump table.

Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Set breakpoints with F9 on the lines tagged @cmov and @jump, and press F5 twice.

At the first stop value is 70 and limit is 50. Answer, press F10 to see the result, and then F5.

At the second stop code is 2, a is 30 and b is 12. Look up the entry in the table near the top of the file, counting from 0. Then read the block it points to. The blocks are not in the order of the cases. Answer, set a breakpoint on the line tagged @pick-done, and press F5.
