The rest of explore.s moves rbx instead of using an index. Press F10 twice, for the two lines that add 4 to it:

```asm
    add rbx, 4
    add rbx, 4
    mov eax, [rbx]
    sub rdx, rbx
```

After that the load needs no scale, because rbx already is the address of the item.

The sub is worth remembering. rdx held the address just after the last item. Subtracting two addresses gives the number of bytes between them, so the result says how much of the array is left, counting the item rbx points at. Divide by the item size and you have the number of items.

A loop that moves a pointer often stops this way. It compares the pointer with the end address, and it needs no counter at all.
