Go back to main.s. It has a record for an order, with a count of 12 and a price of 250:

```c
struct order {
    char kind;
    int count;
    long price;
};
```

The function cost multiplies the two and should return 3000. Press Run (Ctrl+F5) and the first line says 844424930131968000.

Make main.s the active tab, set a breakpoint with F9 on the line tagged @price, and press F5 twice. The count has just been loaded into rax, which shows 0xc000000. The 12 is there, as 0xc, but it is six hexadecimal digits too far left. The load started three bytes early, so it took three bytes of padding and then the first byte of the count.

The function uses offsets 1 and 5, as if there were no padding. Work out where count and price start, using the size of each field, and correct both loads. {{gas:The .balign lines}}{{nasm:The align lines}} in the data section show where the gaps can be.

To check it, set a breakpoint on the ret tagged @cost-done and debug again. rax should be 3000, or 0xbb8.
