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

With the `explore.s` tab in front, press F5. The program stops on its first line. Answer the question, then press F11 (step one instruction) twice and watch which file the editor shows. Then press Shift+F5 (Stop).

Breakpoints work in an included file too. Open `lib/twice.inc`, click the `add` line and press F9. Click the `explore.s` tab and press F5, which stops on the first line, then F5 again, which stops in `twice.inc`. Remove the breakpoint with F9 on the same line and press Shift+F5.

{{gas:}}{{nasm:Breakpoints in included files need NASM 2.16 or newer: with 2.15 the debugger cannot find them.}}

One set of labels means a name can be used once. Add a line `twice:` just above `mov rdi, rbx` in `explore.s` and press Ctrl+F5 (Run). The build fails because the label is {{gas:already defined}}{{nasm:redefined}}. Remove your line again.
