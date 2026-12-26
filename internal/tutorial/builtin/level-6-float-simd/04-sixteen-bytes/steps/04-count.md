Write count in main.s. It gets the address of a text in rdi and its length in rsi. Return how many times the letter e occurs, in rax. The address is not a multiple of 16, and there is no zero at the end of the text.

letters holds 16 times the letter e. It is aligned, so you can use it directly:

```asm gas
pcmpeqb xmm0, [rip + letters]
```

```asm nasm
pcmpeqb xmm0, [rel letters]
```

The number of matches is the number of 1 bits in the mask. You counted 1 bits before with a shift and a mask. This way takes one round for each 1 bit:

```asm
lea edx, [rax - 1]
and eax, edx
```

It clears the lowest 1 bit of eax. Repeat until eax is 0.

As in the last lesson, use 16 bytes at a time while there are 16 left, and look at the rest one by one. Press Run and type a line of text. When it works, press Run Tests.

```text
7 for all_e
  each block counted as one

32 for all_e
  the rest is missing

47 for all_e
  read past the end of the text

a crash with 16 or more
  pcmpeqb with [rdi], or movdqa
```

What you learned: pcmpeqb compares 16 bytes at once and pmovmskb turns the answers into one bit per byte. bsf finds the first match, after you have checked that the mask is not 0.
