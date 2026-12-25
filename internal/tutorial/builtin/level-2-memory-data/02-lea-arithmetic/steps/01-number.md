First steps used lea to put the address of a label in a register. The instruction never looks at memory. It takes the expression in the brackets, works out the number, and stores that number.

So the number does not have to be an address. Compilers use lea for ordinary arithmetic all the time, and you will see it in almost any compiled program. This function returns 5 * x + 3:

```asm
    lea rax, [rdi + rdi*4 + 3]
    ret
```

With mov and add it would take several instructions. The lea does it in one, leaves rdi alone, and puts the result in a different register.

What you can write is limited to what an address can be:

```text
[base + index*scale + constant]
```

The scale is 1, 2, 4 or 8. With the same register as base and index you can multiply by 2, 3, 5 or 9. For 6 or 7 you need a second instruction, or imul.
