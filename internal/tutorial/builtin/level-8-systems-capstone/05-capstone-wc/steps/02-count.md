If main.s is still paused, end the session with Stop (Shift+F5).

The buffer of this program has 64 bytes, so most files arrive in several pieces. Before you count anything, look at a program that counts the words of a text in two pieces. Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. Read `count_words`, set breakpoints with F9 on the lines tagged @first and @total, and press F5 until you are on @first. Answer the question and press F5 again.

End the session and go back to main.s. In `count_file`, write the loop marked Step 2:

```c
while ((n = read(fd, buffer,
                 64)) > 0)
    count_piece(buffer, n);
close(fd);  /* from step 1 */
if (n < 0)
    goto cannot_read;
```

Keep n in `r13`, which is saved already. close puts its own result in `rax`.

read may return fewer than 64 bytes before the end of the input. On the Console it returns after each line you type. Only 0 means that there is nothing left.

Then write `count_piece`. The totals and `in_word` are in memory, and `count_file` sets them to 0 for each file:

```c
void count_piece(
    unsigned char *p, long n) {
  bytes += n;
  while (n > 0) {
    if (*p == 10)
      lines++;
    if (*p == ' ' ||
        (*p >= 9 && *p <= 13)) {
      in_word = 0;
    } else if (!in_word) {
      in_word = 1;
      words++;
    }
    p++;
    n--;
  }
}
```

A word is anything between white space: spaces, and the codes 9 to 13. 9 is the tab and 10 the newline. The number of lines is the number of newlines, so a last line without one is not counted. The real `wc` does the same.

Press Run. The program now complains about `.` as well, because reading a folder fails. The numbers are still zeros. Then the program seems to hang, but it has only reached `-` and waits for input. Type some text in the Program Input row under the Console and press Enter, then press Ctrl+D there to end the input.

To see your totals, use the debugger. If the breakpoint on the line tagged @opened is still set, remove it first by pressing F9 on that line again. Otherwise F5 stops there each time. Now set a breakpoint on the line tagged @counted and press F5 until the debugger stops there. The first time is for poem.txt. Press F10, and `rdi` holds the number of lines. It should be 5. F10 past the call and once more shows the words, and then the bytes in the same way.
