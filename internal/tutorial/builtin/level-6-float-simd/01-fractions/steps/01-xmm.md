rax and its neighbours hold whole numbers. Numbers with a fraction have registers of their own: xmm0 to xmm15.

```asm
weight:
    .double 2.9
```

.double puts a number in memory in a format called double. It takes 8 bytes, the same as a C double. These instructions work with it:

```text
movsd  load or store
addsd  add
subsd  subtract
mulsd  multiply
divsd  divide
```

The sd at the end stands for scalar double, which means one number of the type double.

You cannot write movsd xmm0, 2.9, because there is no form with a constant. Put the number in memory and load it from there.
