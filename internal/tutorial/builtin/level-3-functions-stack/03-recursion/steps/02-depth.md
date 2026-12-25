Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. The program copies rsp to rbx before the first call, so you can measure how far the stack has grown.

Set a breakpoint with F9 on the line tagged @bottom. It runs only once, in the call where n is 0. Press F5, then F10 until you are on the first call, and answer the question. F5 takes you to the breakpoint.

The next question is about the line you are on now:

```asm
bottom:
    mov rax, [rsp + 16]
```

It looks past its own frame. Use the picture on the last page to see what is there, answer, and press F10.

Afterwards set a breakpoint on the line tagged @add and press F5 a few times. You stop there once for each call that was waiting, with 1, 2 and 3 on top of the stack.
