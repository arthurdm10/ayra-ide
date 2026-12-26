The program still says "saved to the log", and that is not true. It wrote to descriptor 99, which failed. The result goes to a function named check after every call, but check does nothing yet. Write it:

```c
void check(long result) {
    if (result < 0)
        exit(1);
}
```

The result is in rdi. To end the program, use the exit system call, number 60, with the status in rdi. A status other than 0 tells whoever started the program that it failed. In a script, that can stop the next command from running.

One of the texts is empty, so its write returns 0. That is a success with nothing to do, and check has to let it pass.

Press Run. The program should print two lines and end with exit code 1:

```text
Ferry times
09:15 Island
```

If it stops after the title, 0 was treated as a failure. If the last line still appears, no failure was noticed. Check that you used a signed jump: read as unsigned, -9 is a very large number and never below 0.

When both lines and the exit code are right, press Run Tests.

What you learned: a system call reports failure with a negative number in rax, and the program goes on unless you look. Check the result with a signed comparison, let a write of 0 bytes pass, and end with a status other than 0 when something failed.
