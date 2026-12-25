Go back to main.s and press Run (Ctrl+F5). The program waits for a line of input near the end, so type -42 in the Console and press Enter. As before, you have five seconds.

It should list the three arguments, and the list has four lines. The first is the path of the program itself. That path is different on every computer, which is why a program should not treat it as one of its arguments.

The loop uses rbx as the index and prints argv[rbx]:

```asm
    mov rdi, [r13 + rbx*8]
```

r13 is the address of argv[0]. Find the line that sets the first index and change it.

Then set a breakpoint with F9 on the line tagged @listed and press F5 until the debugger stops there. r14 counts the printed arguments and should be 3.
