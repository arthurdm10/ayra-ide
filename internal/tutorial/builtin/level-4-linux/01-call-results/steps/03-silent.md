Go back to main.s and press Run (Ctrl+F5). It should print a title and one departure, but the title is missing:

```text
09:15 Island
saved to the log
```

The exit code is 0, which means success. Nothing in this output tells you that something failed.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @title-result, and press F5 until the debugger stops there. rax holds the result of the first write. Its hexadecimal value ends in f2, and the whole number is -14.

The table calls that a bad address. The address belongs in rsi, so look at the line that fills it. rsi now holds the first eight letters of the title and not the place where they are stored.

Fix the line and debug again. rax should be 12 this time, one for each byte of the title.
