A dart lands on a board with three circles around the same centre:

```text
radius  points
1       10
5       5
10      1
beyond  0
```

A dart exactly on a circle belongs to it.

Write score in main.s. It gets the position of the dart as two doubles, x in xmm0 and y in xmm1, measured from the centre. Return the points in rax.

The distance from the centre is the square root of x * x + y * y. There is an instruction for square roots, sqrtsd, but you do not need it here. If the distance is at most 5, its square is at most 25. So compare the square with the squares of the three circles.

The program reads x and y in tenths. The input -35 35 means -3.5 and 3.5.

Constants go into .rodata, next to ten.
