Press Run (Ctrl+F5). The program does not start, because the assembler stops with an error:

```text
main.s:8: Error: no such instruction: `mvo rax,60'
```

Read the message from left to right: the file, the line number, then the text the assembler could not make sense of. It quotes the whole instruction, not only the bad word, so you still have to work out which part is wrong. The editor marks the same line, and F8 jumps to it.

The first word of an instruction is its mnemonic, the name of the operation. The assembler accepts a fixed list of mnemonics, and a misspelled one is not on that list.

Fix the line and press Run again. When the program builds and runs, the console ends with a line like this one:

```text
[run] exit code = 0 (0x0) in 1ms
```
