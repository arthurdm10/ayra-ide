This lesson comes with a second program, explore.s. It computes nothing useful. You will run it one instruction at a time in the debugger and say what rax will hold before each change happens.

Open explore.s from the Files tab, then come back to the Learn tab. With explore.s as the active tab in the editor, press F5. The debugger builds the file in the active tab, starts it, and pauses on the first instruction:

```asm
    mov rax, 5
```

The marked line has not run yet. It is the one that runs next. The Registers panel shows the values as they are at this moment, so rax does not hold 5.

While you are paused here, the lesson panel asks for a prediction. Type a number, in decimal or in hexadecimal with 0x in front, and submit it. Then press F10, Step Over, which runs the marked line and pauses on the one after it. The lesson panel now shows your number beside the real one and says why. In the Registers panel, a * marks each register that the step changed.

A wrong prediction still completes the objective, so answer before you step, even when you are unsure. If you step first, press Ctrl+Shift+F5 to restart from the top. F5 will not go back: while the program is paused it means Continue, and with nothing to stop it the program runs to its end.

Another register changes on every step too. That is rip, which holds the address of the next instruction.
