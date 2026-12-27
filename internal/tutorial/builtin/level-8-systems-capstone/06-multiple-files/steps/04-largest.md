End any debug session with Shift+F5 and remove your breakpoints before you go on to `main.s`.

`main.s` reads a count, then that many numbers, and prints their total and the largest of them. It gets `read_list` from `lib/input.inc`. The other three functions, `total`, `largest` and `smallest`, are written in `main.s` itself. Move them into a file of their own, and add the third line the tests want: the largest minus the smallest.

- In the Files tab, right-click the `lib` folder, choose New File…, type `stats.inc` and press Create.
- Give the new file an include guard. Cut the three functions and their comments out of `main.s` (select them, Ctrl+X) and paste them between the guard's lines (Ctrl+V).
- Include the new file in `main.s`. Choose the line with care: the file is pasted there, and pasted instructions run like any other when execution reaches them.
- Call `smallest` and print the largest minus the smallest.

Press Ctrl+S in both files. To try the program by hand, press Ctrl+F5 (Run). It waits for input: type a line such as `3 4 9 2` (a count of 3, then three numbers) in the input row under the Console and press Enter. Shift+F5 ends it. Then press Run Tests. Show Solution opens two tabs, one for each file.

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

What you learned: an include pastes a file into the one being assembled, so you can move functions into a file of their own, as long as execution cannot fall into them. `include_paths` tells the assembler where to look, and a guard makes a file safe to include twice.
