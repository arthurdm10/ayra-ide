A buffer on the stack has neighbours. The function keep_text in explore.s has two locals, a buffer of 8 bytes and a price, and it sets the price to 300:

```asm gas
    push rbp
    mov rbp, rsp
    sub rsp, 16
    mov qword ptr [rbp - 8], 300
```

```asm nasm
    push rbp
    mov rbp, rsp
    sub rsp, 16
    mov qword [rbp - 8], 300
```

These four values now lie next to each other, 8 bytes each:

```text
[rbp - 16]  the buffer
[rbp - 8]   the price
[rbp]       the caller's rbp
[rbp + 8]   the return address
```

The function then copies a text into the buffer, one byte at a time, up to and including the zero at its end. It starts at [rbp - 16] and goes towards higher addresses, so towards the price.

The loop checks for the end of the text. Nothing in it checks for the end of the buffer. The CPU does not know that a buffer is there, and a store to [rbp - 8] is as good to it as any other.
