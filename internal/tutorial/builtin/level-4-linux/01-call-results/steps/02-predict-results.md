Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. It writes the same text twice, first to descriptor 1 and then to descriptor 99.

```asm gas
msg:
    .ascii "ready\n"
msg_len = . - msg
```

```asm nasm
msg:
    db "ready", 10
msg_len equ $ - msg
```

Press F5, then F10 until you are on the first syscall. Count the bytes of the text to answer the question. The \n is one byte.

Answer the second question on the other syscall. Nothing has opened descriptor 99, so look for the reason in the table of the previous step. You can type a negative number.

The Registers panel shows rax in hexadecimal. A small negative number starts with many f digits there.
