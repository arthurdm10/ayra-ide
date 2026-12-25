Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. The program looks for the letter i in this text:

```text
a bird in a tree
0123456789
```

The first lines put the letter i in all 16 bytes of xmm0. The multiplication copies it into four bytes, and pshufd copies those into all four lanes.

Set a breakpoint with F9 on the line tagged @mask and press F5 twice. Work out the mask as a number, answer, and press F10. Then answer the question about bsf and press F10 again.
