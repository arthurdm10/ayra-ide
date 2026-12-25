A C compiler turns C into assembly. If you can read its output, you can see what a program does when you have no source code. You can also find out why a program is slow, or what a crash in the debugger is about.

This function was compiled twice with GCC:

```c
long score(long hits,
           long misses) {
    long gain = hits * 10;
    long loss = misses * 3;
    return gain - loss;
}
```

The option -O0 turns optimization off, and that is also what you get without any option. Each variable has a place in memory. Every line of C reads its variables from there and writes the result back. The code is long, but you can follow it line by line.

With -O2 the compiler looks for faster code. Variables stay in registers, and some of them disappear. score takes 5 instructions instead of 19.

Both versions are in {{gas:explore.s. GCC writes QWORD PTR in front of a memory operand to say that it means 8 bytes. DWORD PTR is 4 bytes and BYTE PTR is one.}}{{nasm:explore.s, rewritten for NASM. GCC writes QWORD PTR in front of a memory operand to say that it means 8 bytes. NASM writes qword. Likewise, dword is 4 bytes and byte is one.}}
