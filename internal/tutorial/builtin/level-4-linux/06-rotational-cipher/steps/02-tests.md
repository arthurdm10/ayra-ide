Press Run Tests. There are 14 texts, most of them short.

If only longer_than_64_bytes fails, the program reads once and stops.

If only boundary_characters fails, a comparison is off by one. That text has the characters just before and just after each alphabet, such as @ and [ around the capitals.

```text
z with key 1 gives {
  no step back to a

a with key 26 gives {
  26 steps have to give a again
```

A small z is 122, and 122 + 26 is 148. That fits in a byte as an unsigned number but is negative as a signed one. It is easier to subtract 'a' first and work with numbers from 0 to 25.
