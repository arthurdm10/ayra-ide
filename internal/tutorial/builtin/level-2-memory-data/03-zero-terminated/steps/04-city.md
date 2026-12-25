Go back to main.s and press Run (Ctrl+F5). The first two lines should be the name of a city and its length:

```text
Lisbon
6
```

You get LisbonPortugal and 14 instead. The function length has the same loop as explore.s, and it is correct. PRINT_STRING is correct too, and both give the same wrong answer, so look at what they were given.

Make main.s the active tab and set a breakpoint with F9 on the line tagged @compare. Press F5 until the debugger stops there with rax at 6. The loop has read all of Lisbon and is about to test the next byte. In a correct string that byte is 0. Here it is 80, the letter P.

The mistake is in the .rodata section. Fix it, set a breakpoint on the ret tagged @length-done, remove the other one, and debug again. rax should be 6.

In a larger program the bytes after an unfinished string can be anything. Sometimes the first one happens to be 0 and the bug stays hidden.
