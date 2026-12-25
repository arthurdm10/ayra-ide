The next three lines keep the sign:

```asm gas
movsx rax, byte ptr [rip+small]
movsx eax, byte ptr [rip+small]
movsxd rax, eax
```

```asm nasm
movsx rax, byte [rel small]
movsx eax, byte [rel small]
movsxd rax, eax
```

The first one fills all of rax, so predict what the whole register is worth. You can type a negative number in decimal.

The second differs only in its destination. It widens the byte to 32 bits, and what happens to the upper half of rax is the rule for 32-bit writes again. Work it out in hexadecimal: write down eax first, then put the upper eight digits in front of it.

This is an easy mistake to make, because eax on its own really does hold -5. The trouble starts when a later line uses rax.

The third line repairs it. It reads the 32-bit value in eax and widens it to 64 bits, sign included. When all three predictions are done, press F5 to finish.
