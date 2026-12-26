copy reads once and stops. Change it so that it copies everything and counts the lines:

```c
long copy(void) {
    long lines = 0;
    long n;
    while ((n = read(0, buffer,
                     64)) > 0) {
        long i = 0;
        while (i < n) {
            if (buffer[i] == 10)
                lines++;
            i++;
        }
        write(1, buffer, n);
    }
    return lines;
}
```

At the end of the input, read returns 0. A negative result is an error, so leave the loop for both.

A shorter piece than you asked for does not mean the end. Run Tests sends the input through a pipe, which hands over up to 64 bytes at a time and pays no attention to lines. In the Console each read returns one line. Only 0 is the end in both cases. Run Tests does not notice if you stop at a short piece, but the Console does: the program ends after your first line.

copy already saves rbx for you. Keep the number of lines there, because syscall overwrites rcx and r11. The newline is the character with code 10.

To try it, press Run (Ctrl+F5). Type a few lines in the Console, and each one is printed again. Press Ctrl+D there to end the input, and the number of lines appears.

Then press Run Tests:

```text
long_line shows 0 lines
  read only once

every test killed by a signal
  no check for 0

the count is a large number
  count lost in a syscall
```

What you learned: read returns how many bytes it received, which is often fewer than you asked for, and adds no zero after them. Use that number, and keep reading until the result is 0 or negative.
