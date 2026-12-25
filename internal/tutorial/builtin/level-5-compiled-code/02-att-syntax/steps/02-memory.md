Memory operands look different too:

```text
Intel  [rbx + rcx*4 + 4]
AT&T   4(%rbx,%rcx,4)
```

The number in front of the parentheses is added to the address. Inside are the base, the index and the scale. You can leave parts out: (%rdi) is [rdi].

Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. {{gas:The whole file is in AT&T syntax.}}{{nasm:NASM reads only Intel syntax, so each line has its AT&T version in the comment beside it.}}

```asm gas
list:
    .long 12, 25, 40, 58, -3
```

```asm nasm
list:
    dd 12, 25, 40, 58, -3
```

Each item is 4 bytes. Press F5, then F10 until you are on the line tagged @load. rbx holds the address of the list and rcx is 1. Work out which item the line reads, and answer.

Press F10 to see the result. You are now on the subl line. Answer the second question and press F10 again.
