You have two cookies and give one away. Read a name from the input and say:

```text
One for Alice, one for me.
```

If the line is empty, use the word you:

```text
One for you, one for me.
```

This time main.s has only the exit call, and you write the rest, including the sections. Put the fixed parts of the sentence in .rodata and a buffer in .bss. A name has at most 60 characters, so 64 bytes {{gas:}}{{nasm:(resb 64) }}are enough, and one read gets the whole line.

You don't need to join the pieces in memory. Three write calls in a row print one sentence.

read counts the newline that Enter adds. It should not be printed after the name.
