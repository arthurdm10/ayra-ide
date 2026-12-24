A chicken coop has a row of nests, and a small computer sends their state as one number. Each nest is one bit: 1 if there is an egg in it, 0 if it is empty. The number 89 comes in. How many eggs are there?

```text
89 = 1 0 1 1 0 0 1    4 eggs
16 = 0 0 1 0 0 0 0    1 egg
```

Write count_ones in main.s. It gets a 32-bit number in edi and returns the number of 1 bits in rax.

You know how to look at the lowest bit with a mask, and how to move the next bit into its place. Put the two in a loop.

Your processor almost certainly has an instruction that does this, called popcnt. Leave it out this time.
