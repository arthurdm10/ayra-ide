To find a number in a list you can look at every item. If the list is sorted, there is a faster way. Look at the item in the middle: if it is too small, the number can only be to the right of it, and if it is too large, only to the left. Either way half of the list is gone after one look.

This is a search for 8:

```text
index  0 1 2 3 4 5 6
item   1 3 4 6 8 9 11
look 1       ^
look 2           ^
look 3         ^
```

The first look finds 6, which is too small, so indexes 0 to 3 are out. The second finds 9, which is too large. Only index 4 is left, and the 8 is there.

Write find in main.s. It gets the address of the list in rdi, the number of items in rsi and the value in edx. Return the index of the value in rax, counting from 0, or -1 if it is not in the list. The items are 4-byte integers.

Keep the index of the first and the last item that are still in play, and stop when the first is greater than the last.

The code above your function has seven lists, numbered from 0. It reads two numbers, the list and the value to look for, so the input 2 8 looks for 8 in list 2. The lists table is an array of records, each with an address and a count.
