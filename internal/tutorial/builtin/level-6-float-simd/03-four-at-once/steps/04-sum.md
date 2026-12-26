Write sum in main.s. It gets the address of an array of 4-byte integers in rdi and their count in rsi. Return the sum in eax. The address is not a multiple of 16, and the count can be 0.

Work in three parts:

```text
1  while 4 or more items are
   left, add 4 to 4 totals
2  add up the 4 totals
3  add the last 0 to 3 items
   one by one
```

For part 2, explore.s has the code. Swap the halves and add, swap the neighbours and add, then take lane 0 with movd.

Do not load 16 bytes when fewer than four items are left. You would read whatever comes after the array.

Press Run, then type how many numbers there are and the numbers, for example 5 1 20 300 4000 50000. The third line should be 54321. When it works, press Run Tests.

```text
4321 for the example
  the fifth item is missing

50001 for the example
  only lane 0 was used

a crash with four or more
  movdqa, or paddd with [rdi]
```

What you learned: an xmm register holds four 4-byte integers, and paddd or psubd works on all four at once. pshufd moves lanes around, and movdqa needs an address that is a multiple of 16 while movdqu does not.
