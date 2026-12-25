Press Run (Ctrl+F5) and type two strands, each on its own line. When it works, press Run Tests.

The strands in the tests have up to 100 letters. Three of the seventeen tests pass before you write anything, because their answer is 0.

```text
9 for seventeen
  counted the equal letters

23 for seventeen
  not eax turned 32 bits around,
  and the mask has only 16

21 for seventeen
  read past the end of a strand

1 for seventeen
  counted one for each block

only fifteen fails
  compared with 15, not 16

a crash with 16 or more
  pcmpeqb with [rsi], or movdqa
```

These tests only see the answer and that pcmpeqb is in your file. To make sure that the long strands go through it, set a breakpoint on that line and debug with two strands of 17 letters. You should stop there once.
