Go back to main.s. It is meant to exit with the larger of two signed values, following this C code:

```c
long result = a;
if (result < b) {
    result = b;
}
return result;  /* the status */
```

The values are 23 and 91, so the status should be 91. Press Run and the console reports 23. The program builds and exits normally, and the assembler has no way to tell that the answer is wrong.

Use the debugger to find out where it goes wrong. If explore.s is still being debugged, stop it with Shift+F5. With main.s as the active tab, set a breakpoint with F9 on the line tagged @branch. Press F5 to start, then F5 again to run from the first instruction to the breakpoint. Before you step, read rax and rsi in the Registers panel and decide whether this jump should be taken. Remember what it skips. Then see what the IDE says the jump will do, and press F10 to watch where it lands.

Fix the program and press Run Tests. The repair is one word.

The test only tries one pair of values, so do a second check yourself. Swap the 23 and the 91 and press Run. The status should still be 91. A program that always picked b would pass the test and fail here. Two equal values would tell you nothing, since the larger and the smaller are then the same number. The broken version gets that case right too.

What you learned: cmp subtracts only to set the flags, and a conditional jump reads them. The same bits need jl or jg when they are signed numbers, and jb or ja when they are unsigned.
