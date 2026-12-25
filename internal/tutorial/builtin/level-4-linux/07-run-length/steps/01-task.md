Text with many repeated characters can be written shorter. Put the number of repeats in front of the character:

```text
AABBBCCCC  ->  2A3B4C
WWWWWWWWWWWWB  ->  12WB
XYZ  ->  XYZ
```

A character that stands alone gets no number. Spaces count like letters, and a small letter differs from its capital. This is called run-length encoding, and a run is one group of equal characters.

Read one line, encode it and print the result with a newline after it. The line has at most 200 characters and contains no digits, so there is never a doubt about what is a count.

{{gas:io64.s}}{{nasm:io64.inc}} is included, so PRINT_DEC prints the counts. The buffer line has 256 bytes. If you read at most 255, a zero always follows the text, because .bss starts as zeros.
