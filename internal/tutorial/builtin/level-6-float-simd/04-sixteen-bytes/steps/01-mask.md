To find a letter in a text, you can look at one byte after another. With an xmm register you can look at 16.

pcmpeqb compares two registers byte by byte. There is no room in the flags for 16 answers, so it writes them into the first register. A byte becomes 0xFF where the two are equal and 0 where they are not.

pmovmskb then collects the highest bit of each byte in an ordinary register. Byte 0 gives bit 0, byte 1 gives bit 1, and so on:

```text
text   t  r  e  e
equal  0  0  FF FF
mask   bits 2 and 3: 12
```

If the mask is 0, the letter is not there. Otherwise bsf finds the position of the lowest 1 bit, which is the first match.
