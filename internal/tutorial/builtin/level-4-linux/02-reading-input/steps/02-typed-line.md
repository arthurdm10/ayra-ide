Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Press F5, then F10 until you are on the syscall.

You are going to type the word cat and press Enter. Answer the question for that input first.

Then press F10. The program is now waiting inside read. Click the input line of the Console, type cat and press Enter. The debugger stops on the next line.

```asm gas
mov byte ptr [rsi + rbx - 1], 0
```

```asm nasm
mov byte [rsi + rbx - 1], 0
```

rbx holds the result of read, so this line replaces the last byte you received with a zero. After it comes the counting loop from "Text ends with a zero".

Press F10 until the line tagged @measure and answer the second question. Then set a breakpoint with F9 on @measured and press F5.
