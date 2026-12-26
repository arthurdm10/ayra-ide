The other two lines of the output come from distinct, which counts how many different digits a number has. 1000000 has two, a 1 and a 0. 9876543210 has all ten.

```c
long distinct(long n) {
    char seen[10] = {0};
    long count = 0;
    do {
        long digit = n % 10;
        if (!seen[digit]) {
            seen[digit] = 1;
            count++;
        }
        n = n / 10;
    } while (n != 0);
    return count;
}
```

The array has one byte for each digit. Take 16 bytes for it, because rsp should stay a multiple of 8, and leave the last six unused. With the digit in rdx, seen[digit] is {{gas:byte ptr}}{{nasm:byte}} [rsp + rdx].

The = {0} is work you have to do yourself. The program calls fill_stack before each test, which leaves other values in the memory you are about to use, as earlier calls in a larger program would.

Press Run and compare the last two lines with these:

```text
2 10  correct
0 0   array not set to 0
2 8   only 8 bytes set to 0
7 10  counts every digit
```

If the program dies after 1044, check that you gave the 16 bytes back. A loop that never ends often means rdx was not 0 before the div.

When the lines are right, press Run Tests.

What you learned: you take room on the stack with sub rsp and give it back before the ret, or ret jumps to whatever is on top. With rbp set as a frame pointer, the locals stay at fixed addresses below it. Stack memory holds old values until you write to it, so set a local before you use it.
