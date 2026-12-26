You have written the loop that copies bytes several times. The CPU has an instruction for it:

```asm
    rep movsb
```

It names no operands, because it always uses the same registers:

```text
rsi  address to copy from
rdi  address to copy to
rcx  how many bytes
```

movsb alone copies one byte from [rsi] to [rdi] and then adds 1 to both registers. rep in front of it repeats that rcx times and subtracts 1 from rcx each time.

rep stosb fills memory. It writes al to [rdi], adds 1 to rdi, and repeats that rcx times too. It does not use rsi.

```asm
    mov al, 0
    mov rcx, 16
    rep stosb
```

With rdi on a buffer, this sets 16 bytes to 0.

Whether the addresses go up or down depends on a flag, DF, the direction flag. If it is 0 they go up. cld sets it to 0. DF is 0 when a program starts, and the calling convention wants it to be 0 at every call and ret, so you will often see code without cld.

The opposite is std, which makes the addresses go down. If you ever need it, run cld as soon as you are done. Otherwise the next rep movsb, perhaps in someone else's function, walks the wrong way through memory.
