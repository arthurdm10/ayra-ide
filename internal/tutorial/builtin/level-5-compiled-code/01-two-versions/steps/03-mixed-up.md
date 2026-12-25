Go back to main.s. distance is a translation in the style of -O0, with a place in memory for each variable:

```c
long big = a;    /* rbp - 8 */
long small = b;  /* rbp - 16 */
if (b > a) {
    big = b;
    small = a;
}
return big - small;
```

Press Run (Ctrl+F5). The program calls distance with 12 and 30, which should give 18. It prints -18. Then it waits for two numbers. They are for the next step, so press Stop (Shift+F5).

When you check a translation, note which address belongs to which variable, and then compare one line of C at a time. The comments say what each line should do. Find the two lines where the address does not fit the comment.

Set a breakpoint with F9 on the line tagged @distance-done and debug again. rax should be 18.
