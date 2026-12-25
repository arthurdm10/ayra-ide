Go back to main.s and press Run (Ctrl+F5). It should print timetable.txt and prints no part of it:

```text
result: -9
result: -9
next descriptor: -2
```

-9 is a bad descriptor. It came from read, and there is nothing wrong with the read call. The descriptor it was given is what an earlier call returned.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @descriptor and press F5 until the debugger stops there. rax holds the result of open. The last two digits are fe, so it is -2: no such file.

After a failure, a program that goes on produces more failures, and the last one can point at the wrong place. Look for the first call that returned a negative number.

Compare the name in the program with the one in the Files tab. Fix it and debug again. rax should now be 3.
