A library file often includes what it needs itself, so the same file can easily arrive twice. Try it: end any debug session with Shift+F5, then in `explore.s`, copy the `{{gas:.include}}{{nasm:%include}}` line so that it stands there twice, and press Ctrl+F5. The build fails, because the second copy defines the label `twice` again.

The cure is an include guard: the whole file goes between a test for a name and an end line, and the first pass defines the name. Change `lib/twice.inc` to this:

```asm gas
.ifndef TWICE_INC
.equ TWICE_INC, 1
twice:
    add     rbx, rbx
.endif
```

```asm nasm
%ifndef TWICE_INC
%define TWICE_INC
twice:
    add     rbx, rbx
%endif
```

Press Ctrl+S. The assembler reads included files from disk, so an edit in one that you have not saved is not part of the build. Then click the `explore.s` tab and press Ctrl+F5. Both include lines are still there, but the second one now adds nothing: the Console ends with exit code 10, as with one include.

The IDE's `{{gas:io64.s}}{{nasm:io64.inc}}` has such a guard, and so does `lib/input.inc`. That is why `main.s` and `lib/input.inc` can both include `{{gas:io64.s}}{{nasm:io64.inc}}`.
