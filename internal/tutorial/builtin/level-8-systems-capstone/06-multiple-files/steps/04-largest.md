End any debug session with Shift+F5 and remove your breakpoints before you go on to `main.s`.

`main.s` reads a count, then that many numbers, and so far prints only the count. It gets `read_list` from `lib/input.inc`. The library has a second file, `lib/stats.inc`, that nothing includes yet. Its comments say what each function takes and returns.

The tests want three other lines instead of the count: the total of the numbers, the largest one, and the largest minus the smallest. There is at least one number, and any of them may be negative.

- Include `lib/stats.inc` in `main.s`. Choose the line with care: the file is pasted there, and pasted instructions run like any other when execution reaches them.
- Call its functions and print each result on its own line. You do not need to change the library.

Names in an included file are taken: your program cannot use `total`, `largest` or `smallest` for a label of its own. To try it by hand, press Ctrl+F5 (Run). The program waits for input: type a line such as `3 4 9 2` (a count of 3, then three numbers) in the input row under the Console and press Enter. Shift+F5 ends it. When it does what you want, save with Ctrl+S and press Run Tests.

This lesson does not cover separate object files. Large programs are usually assembled file by file, and the linker joins the results. Build in this IDE assembles one file and links that one object, so lessons use includes. In a terminal you can do the other thing yourself. Take a `{{gas:start.s}}{{nasm:start.asm}}` that sets `rbx`, says `call twice` and exits, and a `{{gas:twice.s}}{{nasm:twice.asm}}` that holds `twice` and its `ret`. {{gas:`twice.s` needs the line `.global twice`, which makes the name visible to the linker.}}{{nasm:`twice.asm` needs `global twice` to make the name visible to the linker, and `start.asm` needs `extern twice` to say that it is defined elsewhere.}}

```sh gas
as --64 -o start.o start.s
as --64 -o twice.o twice.s
ld -o prog start.o twice.o
```

```sh nasm
nasm -felf64 start.asm
nasm -felf64 twice.asm
ld -o prog start.o twice.o
```

Without the `global` line, `ld` stops with an undefined reference to `twice`.

What you learned: an include pastes a file into the one being assembled, so labels are shared and position matters. `include_paths` tells the assembler where to look, and a guard makes a file safe to include twice.
