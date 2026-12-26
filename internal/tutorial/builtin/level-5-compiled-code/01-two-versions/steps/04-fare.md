Translate this function. It computes the price of a taxi ride in cents:

```c
long fare(long km,
          long night) {
    long cents = 250 + km * 120;
    if (km > 20)
        cents -= 300;
    if (night)
        cents += 150;
    return cents;
}
```

if (night) means "if night is not 0". Any other number counts as true, so do not compare with 1.

You can give each variable a place in memory, as -O0 does, or keep everything in registers. The result counts, and your code does not have to look like GCC's.

There is a form of imul with three operands. It multiplies the second by the third and puts the product in the first:

```asm
imul rax, rdi, 120
```

Press Run and type the kilometres and the night flag, for example 10 1. That ride costs 1600. When it works, press Run Tests.

```text
2350 for 20 km by day
  20 is not more than 20

1210 for 8 km and night 2
  only 1 was taken as night
```

What you learned: without optimization a compiler keeps every variable in memory, and with -O2 it keeps values in registers and uses fewer instructions. Both versions return the same result, so your translation may take either style.
