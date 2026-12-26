Write average in main.s. It gets the address of an array of 8-byte integers in rdi and their count in rsi, and returns the average as a double in xmm0. The code above it multiplies the result by 100 and rounds it, so 1.67 is printed as 167.

Set the total to 0 first. A register has no useful value until you put one there:

```asm
pxor xmm0, xmm0
```

This sets all bits of xmm0 to 0, and those are also the bits of 0.0.

cvtsi2sd can read from memory. Then you have to say how large the integer is:

```asm gas
cvtsi2sd xmm1, qword ptr [rdi]
```

```asm nasm
cvtsi2sd xmm1, qword [rdi]
```

Press Run, then type how many numbers there are and the numbers, for example 3 1 2 2. The second line should be 167. When it works, press Run Tests.

```text
100 for 3 1 2 2
  divided as integers

500 for 3 1 2 2
  not divided at all

0 for 3 1 2 2
  items loaded with movsd, not
  converted

a huge negative number
  count copied with movq, not
  converted
```

What you learned: doubles live in the xmm registers and have their own instructions, such as movsd, addsd and divsd. cvtsi2sd, cvtsd2si and cvttsd2si convert between integers and doubles, while movq only copies the bits.
