The rest of explore.s measures the same text twice. First it subtracts the address of the label text from that of text_end, a label placed right after the string. Then a loop counts:

```asm gas
    mov rcx, 0
next:
    cmp byte ptr [rbx + rcx], 0
    je counted
    add rcx, 1
    jmp next
counted:
```

```asm nasm
    mov rcx, 0
next:
    cmp byte [rbx + rcx], 0
    je counted
    add rcx, 1
    jmp next
counted:
```

The loop looks at a byte before it counts it. When the byte is the zero, it leaves without adding 1.

Step to the sub with F10 and answer the first question. For the second, set a breakpoint with F9 on the line tagged @counted, answer when you are asked, and press F5 to run the whole loop.
