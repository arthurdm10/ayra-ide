In this lesson you build a small version of `wc`, a program that counts the lines, words and bytes of files. It takes four steps, all in main.s, and the program runs after each of them. The first three give you the complete program. The fourth makes one part of it faster and is optional.

For each path on the command line it prints one line, with a single space between the parts:

```text
lines words bytes path
```

The path `-` stands for the input, as it does for many Linux programs. The IDE starts this lesson with four arguments from .ayra.json:

```sh
./main poem.txt missing.txt . -
```

There is no file missing.txt, and `.` is the folder the program runs in.

Press Run (Ctrl+F5). You get four lines of zeros, one of them for the missing file. `_start` already walks through the arguments as in "Program arguments" and calls `count_file` for each path. Without arguments it uses `-`. If any call returns 1, the exit code is 1.

First write `open_input`, which returns a descriptor:

```c
long open_input(char *path) {
    if (path[0] == '-'
        && path[1] == 0)
        return 0;
    return open(path, 0);
}
```

Then do the two parts of `count_file` that are marked Step 1. If the descriptor is negative, jump to `cannot_read`. That code is there already. It writes a message to descriptor 2, the place for errors, so that it does not end up between the results when they go to a file. The other part closes the descriptor, as in "Files".

Press Run again:

```text
0 0 0 poem.txt
wc: missing.txt: cannot be read
0 0 0 .
0 0 0 -
```

The exit code is now 1. Linux lets you open a folder like a file, so there is no message about `.` yet.

You cannot see here whether you closed the file, but the debugger shows it. Set a breakpoint with F9 on the line tagged @opened and press F5 until the debugger has stopped there four times. `rax` should be 3, then -2, then 3 again, then 0. If the third number is 4, poem.txt is still open.

Run Tests passes no test until step 3, because every test compares printed numbers. Until then, the objectives of each step show how far you are.
