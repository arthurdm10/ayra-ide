Two instructions turn a double into an integer. cvttsd2si cuts the fraction off. cvtsd2si rounds to the nearest integer, and a number exactly halfway goes to the even one, so 2.5 becomes 2. To go the other way, use cvtsi2sd.

The names are easier to read in parts: cvt is convert, si is signed integer, and the second t in cvtt is truncate.

Open explore.s from the Files tab, come back to the Learn tab, and keep explore.s as the active tab. Set a breakpoint with F9 on the line tagged @cut and press F5 twice. Answer the question and press F10.

A double is stored in three fields:

```text
bit 63      sign
bits 52-62  exponent + 1023
bits 0-51   fraction
```

8.0 is 1.0 times 2 to the power of 3, so its exponent is 3. movq copies the 64 bits into rax without converting anything. Set a breakpoint on the line tagged @exponent, press F5, and work out what is left of 8.0 after the shift.
