Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5, then F10 three times. rbx now holds the address of numbers, rdx holds the address where the array ends, and rcx is 1.

The next three lines are loads:

```asm
    mov eax, [rbx + rcx*4]
    mov eax, [rbx + rcx*8]
    mov rax, [rbx + rcx*4]
```

Only the first is right for 4-byte items. For the second, work out how many bytes past numbers it reads, and which item starts there.

The third goes to the right place but its destination is rax, so it reads 8 bytes. The first 4 become the lower half of rax and the next 4 the upper half. Type that prediction in hexadecimal, with eight digits for the lower half.
