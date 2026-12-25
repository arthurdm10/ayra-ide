DNA is written as a string of four letters: A, C, G and T. Count how many times each one occurs.

```text
GATTACA    A 3  C 1  G 1  T 2
```

Write count_letters in main.s. It gets the address of the string in rdi and the address of the counters in rsi. The counters are an array of four 8-byte integers, in the order A, C, G, T:

```text
[rsi]       A
[rsi + 8]   C
[rsi + 16]  G
[rsi + 24]  T
```

The counters hold 99 when your function starts. In a real program you often get memory that somebody else has used, so set all four to 0 before you count.

If the string has any other character in it, it is not DNA. Set all four counters to -1 and return.

The code above your function reads a line, calls count_letters and prints the four counters on one line. read_line is the same as in the last exercise.
