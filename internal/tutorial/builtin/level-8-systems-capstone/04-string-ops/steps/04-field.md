If explore.s is still paused, end the session with Stop (Shift+F5). Then go back to main.s. Programs that print tables put each text into a field of fixed width. Here the field has 10 characters, and dots fill what the text leaves free:

```text
cat          [cat.......]
abcdefghij   [abcdefghij]
abcdefghijk  [abcdefghij]
```

Press Run (Ctrl+F5), type cat in the Program Input row under the Console and press Enter. The program prints ten # characters, the old contents of the field, because fill_field does nothing yet.

Write fill_field with rep movsb and rep stosb:

```text
1. n = length, but at most 10
2. copy n bytes of the text
3. write 10 - n dots after them
```

rdi, rsi and rdx already hold the field, the text and the length. Work out 10 - n before the copy, because rcx is 0 after it.

You need no special case for a text of 10 letters. The number of dots is then 0, and rep stosb writes nothing.

You do need the limit in the first line. rep takes rcx as an unsigned number, so 10 - 11 would not be -1 repetitions but about 18 quintillion. The dots would run on until they leave the program's memory.

Then press Run Tests:

```text
] is missing for short texts
  too many dots

every test killed by a signal
  rcx wrong or not set

only long texts killed
  no limit of 10

# still in the field
  too few dots
```

What you learned: rep movsb copies rcx bytes from [rsi] to [rdi], and rep stosb fills rcx bytes at [rdi] with al. Afterwards rcx is 0 and the addresses are one past the last byte, ready for the next piece. With 0 in rcx they do nothing, and DF must be 0 for them to go up.
