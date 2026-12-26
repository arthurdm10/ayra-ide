The program adds up the three arguments and prints 0, because parse does nothing yet. It gets the address of a text and returns the number written there:

```c
long parse(char *p) {
    long value = 0;
    int minus = 0;
    if (*p == '-') {
        minus = 1;
        p++;
    }
    while (*p >= '0' &&
           *p <= '9') {
        value = value * 10
              + (*p - '0');
        p++;
    }
    if (minus)
        value = -value;
    return value;
}
```

For the text 307, value goes through 3, 30 and 307. Each new digit moves the earlier ones one place to the left.

Subtracting '0' turns a character into its digit: '7' is 55, and 55 - 48 is 7. Load one byte at a time with movzx, so that the rest of the register is 0. imul rax, rax, 10 multiplies by 10.

parse stops at the first character that is not a digit. That can be the zero at the end, a newline, or a letter.

The last line of the output is the number you type. Press Run, type -42 and compare:

```text
sum: 35     typed: -42
  correct
sum: 42     typed: 0
  no check for '-'
sum: 1043   typed: -570
  '0' not subtracted
```

When the lines are right, press Run Tests. If only the tests with ten digits fail, the value was kept in 32 bits.

What you learned: at _start the number of arguments is at [rsp], and their addresses follow, with the name of the program first. Each argument is text that ends with a zero, so you turn digits into a number yourself.
