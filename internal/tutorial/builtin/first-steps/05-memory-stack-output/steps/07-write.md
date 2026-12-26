The program no longer crashes, but it still prints nothing. Printing takes a system call named write, which has three arguments:

```text
rax  1, the number of write
rdi  where: 1 is standard output
rsi  address of the first byte
rdx  how many bytes to write
```

In C the call you need is:

```c
write(1, msg, msg_len);
```

The kernel does not look for the end of the text. If the count in rdx is too large, you also get whatever follows msg in memory. The file lets the assembler do the counting:

```asm gas
msg_len = . - msg
```

```asm nasm
msg_len equ $ - msg
```

The {{gas:dot}}{{nasm:$}} means the current address, so this is the distance from msg to the end of the text{{gas:. The result is a constant, so use it without brackets. Write OFFSET msg_len for the count, because the Clang assembler reads a plain msg_len as an address in memory and the program crashes. With GAS both forms mean the number.}}{{nasm:, and equ gives that number a name. It is a constant, so use it without brackets. With brackets, NASM would read from memory at the address 10, and the program would crash.}}

Add the call at the @print comment, before the exit code, and press Run Tests. The test compares the output byte for byte, including the newline at the end:

```text
3 + 4 = 7
```

If nothing appears, step over the syscall and look at rax. The kernel puts the return value there: the number of bytes written, 10 here, or a small negative number if the call failed. A value of -14 means that rsi was not a usable address. That happens when you load the text with mov where you wanted its address from lea.

The syscall instruction also overwrites rcx and r11. The processor uses them to remember where to return and what the flags were. A loop that counts in rcx and prints on each pass will lose its count, so keep the counter in another register, such as rbx, or push rcx before the call and pop it afterwards.

What you learned: square brackets read or write memory, while lea only works out the address. push and pop move rsp by 8 and return values in reverse order, and write prints bytes from an address you give it.
