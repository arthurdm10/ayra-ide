So far each program of yours was one file. `explore.s` has a line that names a second one, `twice.inc`, in the folder `lib`:

```text gas
    mov     rbx, 5
.include "twice.inc"
    mov     rdi, rbx
```

```text nasm
    mov     rbx, 5
%include "twice.inc"
    mov     rdi, rbx
```

`{{gas:.include}}{{nasm:%include}}` is an order to the assembler, not an instruction of the processor. The assembler reads the other file as if its text stood at that line. The result is one object file with one set of labels, and the linker never hears of the second file.

With the `explore.s` tab in front, press F5. The program stops on its first line. Answer the question, then press F11 (step one instruction) twice and watch which file the editor shows. Breakpoints work in an included file too: click in it and press F9. When you are done, remove any breakpoint you set (F9 on the same line) and press Shift+F5 (Stop).

One set of labels means a name can be used once. Add a line `twice:` just above `mov rdi, rbx` in `explore.s` and press Ctrl+F5 (Run). The build fails because the label is {{gas:already defined}}{{nasm:redefined}}. Remove your line again.
