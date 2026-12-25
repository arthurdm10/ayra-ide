Go back to main.s and press Run (Ctrl+F5). It prints four lines, and all but the 21 are wrong. This step is about the first line, which should be the larger of two file sizes:

```c
unsigned int larger(
    unsigned int a,
    unsigned int b)
{
    unsigned int result = a;
    if (result < b) {
        result = b;
    }
    return result;
}
```

The sizes are 3000000000 and 1200000000 bytes, and the program prints 1200000000. It gets smaller files right, which is how a bug like this stays hidden until somebody opens a big one.

PRINT_DEC and NEWLINE come from {{gas:io64.s}}{{nasm:io64.inc}}, a file supplied with the IDE. PRINT_DEC writes a register as a decimal number and leaves your registers and flags as they were.

Make main.s the active tab and set a breakpoint with F9 on the line tagged @compare. Press F5 to start and F5 again to reach it. Step over the cmp and see what the IDE says about the jump. Then compare 3000000000 with the 32-bit limits from the first step.

The fix is one word. To check it, set another breakpoint on the ret tagged @larger-done, debug again, and look at rax there.
