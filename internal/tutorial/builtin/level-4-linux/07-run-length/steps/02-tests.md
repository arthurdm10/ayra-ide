Press Run Tests. There are ten lines.

```text
1X1Y1Z for XYZ
  a single one needs no count

2A3B without the last run
  the last run was not printed

a strange character for 12W
  a count above 9 has two digits
```

The end of the line is where most mistakes are. If you print a run when the next character is different, the last run has no different letter after it, only the newline. In no_newline there is not even that, and the text ends with the zero.

same_letter_twice is aabaa. The two groups of a are separate runs, so the answer is 2ab2a.
