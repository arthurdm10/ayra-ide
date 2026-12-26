The last line of the output is a sign: Room 12b {zone a}. Write capitals, which changes the small letters of a string to capitals and leaves every other character alone:

```c
void capitals(char *p) {
    while (*p != 0) {
        if (*p >= 'a' &&
            *p <= 'z')
            *p = *p - 32;
        p++;
    }
}
```

Each small letter is 32 above its capital: 'a' is 97 and 'A' is 65. The function changes the string where it is, so load a byte into al, change al, and store al back at the same address. The sign is in .data because .rodata cannot be written.

The if has two conditions, so it needs two compares, and each one jumps past the change. Write cmp al, 'a' and let the assembler look up the number. Characters are unsigned here, so the jumps are jb and ja.

Press Run and compare the last line with these:

```text
ROOM 12B {ZONE A}  correct
Room 12b {zone a}  not stored
ROOM 12B [ZONE A]  no 'z' check
2OOM               no 'a' check
RO                 stored 4 or 8
```

In 2OOM, the R became a 2 because 82 - 32 is 50. The space became 0, and that ended the string. RO comes from storing eax or rax, which also overwrites the characters after the one you changed.

When the line is right, press Run Tests.

What you learned: a string is a row of one-byte character codes that ends with a zero byte. Code finds its length by counting up to that zero, so any string given to code that counts this way needs one.
