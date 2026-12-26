End the session with Stop (Shift+F5) and go back to main.s. It reads a name and prints it with its price, which is always 300. The function print_ticket has a buffer of 24 bytes at [rbp - 32], and the price is above it at [rbp - 8].

Press Run (Ctrl+F5), type one of these in the Program Input row under the Console and press Enter:

```text
Ada
abcdefghijklmnopqrstuvwx
```

The first works. The second has 24 letters, and the price becomes 256. With twice as many letters the program prints a very large price and then dies with SIGSEGV.

The read at the start is safe. Its rdx says 64, and line has 65 bytes. Leave it as it is. The copy needs a limit of its own, because print_ticket has to be safe for any text, wherever it comes from. A name that is too long should be cut to the letters that fit:

```c
char name[24];
long i = 0;
while (i < 23 && text[i] != 0) {
    name[i] = text[i];
    i++;
}
name[i] = 0;
```

The limit is 23 and not 24, because the zero needs a byte too. Check the limit before the store, not after it. The zero now has its own line after the loop, since the loop can end before it reaches the zero of the text.

Change the loop at @copy, then press Run Tests:

```text
letters_24 shows 256
  no room left for the zero

dots and a comma after the name
  no zero after a cut name

letters_23 loses its last letter
  limit too low
```

What you learned: a copy into a buffer needs a limit, because the CPU does not check one for you. Bytes past the end change the next local first, then the saved rbp and the return address, so the crash comes late or not at all. Compare the index with the size before each store, and count the zero at the end.
