Write a function that turns a string around, so robot becomes tobor. It works in place: the result goes where the original was, and there is no second copy.

Use two pointers. One starts at the first character and the other at the last. Swap the two characters, move both pointers one step towards the middle, and do it again until they meet:

```text
r o b o t    swap r and t
^       ^
t o b o r    swap o and o
  ^   ^
t o b o r    met, so stop
    ^
```

Write reverse in main.s. It gets the address of the string in rdi and returns nothing. The string ends with a zero, as in "Text ends with a zero", and that zero has to stay at the end.

The code above your function reads a line of input into text, calls reverse and prints the answer. Below it is read_line, which does the reading. Level 4 explains how it works, so you can leave it alone for now.
