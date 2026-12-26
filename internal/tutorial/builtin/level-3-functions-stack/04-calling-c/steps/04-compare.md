The program sorts its list with qsort. That function can sort anything, because it leaves the comparing to you. It gets the address of a function and calls it whenever it needs to know which of two items comes first:

```c
int compare(const int *a,
            const int *b) {
    if (*a < *b) return -1;
    if (*a > *b) return 1;
    return 0;
}
```

Write compare in main.s. rdi and rsi hold the addresses of the items, so load a value before you compare. The items are 4-byte signed integers. qsort expects rbx, rbp and r12 to r15 back unchanged, like any caller.

Press Run. The first line should be Coffee 2.50, and the list should start and end like this:

```text
-2000000000 ... 2000000000
  correct
2000000000 ... -2000000000
  -1 and 1 swapped
7 ... -3
  read as unsigned
-3 ... -2000000000
  compared by subtracting
```

The last one is a well-known mistake. Returning a - b gives the right sign for small numbers. 2000000000 - (-2000000000) does not fit in 32 bits, though, and comes out negative. The order you get can differ with another version of the library.

If the list is not sorted at all, compare returns 0 every time or compares the addresses.

When the output is right, press Run Tests.

What you learned: a C library function takes its arguments in the registers you already use, and a program that uses the library starts at main. rsp must be a multiple of 16 just before each call. A function that C calls, such as compare, follows the same rules as yours.
