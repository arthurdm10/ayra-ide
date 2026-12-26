If the program is still paused, end the session with Stop (Shift+F5).

The numbers are right, but `u64_to_str` writes the character 0 for every one of them. Division takes a number apart from the right: 156 divided by 10 is 15, and the remainder 6 is the last digit. So the function fills its buffer from the end:

```c
char *u64_to_str(
    unsigned long n,
    char *end) {
    char *p = end;
    do {
        p--;
        *p = '0' + n % 10;
        n = n / 10;
    } while (n != 0);
    return p;
}
```

It returns a second value in `rdx`, the number of digits. That is end minus p. `print_number` passes both to write.

`div rcx` divides the number in `rdx` and `rax` together. It leaves the result in `rax` and the remainder in `rdx`, so set `rdx` to 0 before every division. The loop tests n at its end, which gives the number 0 its one digit.

Press Run. After the message about the folder the program waits for input. Type `one line of text` in the Program Input row under the Console and press Enter, then press Ctrl+D to end the input. The results are:

```text
5 31 156 poem.txt
1 4 17 -
```

If they differ, compare them with these:

```text
5 31 651 poem.txt
  digits in the wrong order

5 33 156 poem.txt
  a word was cut in two

a crash
  rdx not 0 before div
```

Then press Run Tests. Every test uses the same four arguments and gives you a different input. The exit code has to be 1 each time, because missing.txt is always there.

This is a complete program. In a terminal, you can compare it with the real `wc`. The numbers and their order are the same, but the real one:

- lines the numbers up in columns
- adds a line with the total if there are several files
- also prints a line of zeros for a folder
- prints no name if there are no arguments, where yours prints `-`

To count files of your own, change the args in .ayra.json. Put the four back before you run the tests again.
