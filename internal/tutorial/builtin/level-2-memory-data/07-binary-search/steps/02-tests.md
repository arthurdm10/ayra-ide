Press Run Tests. There are twelve searches, and the name of each test says what is special about it. Two of them pass before you write anything, because their answer is 0.

If tests stop after about five seconds, the loop is stuck. Look at which ones:

```text
last_item, missing, too_large
  first = middle, without + 1

too_small, missing, bounds_cross
  last = middle, without - 1
```

You have already looked at the middle item, so leave it out of the next round. Otherwise, with one or two items left, the same middle comes up forever.

A crash in too_small, empty_list and bounds_cross comes from an unsigned jump. In those searches the last index goes down to -1, which ja reads as a huge number. Compare the indexes with jg.

Some wrong answers also have a pattern:

```text
only empty_list gives 0
  last starts at n, not n - 1

one_item gives -1
  jge used where jg is needed

all that are found give -1
  compared rdx, not edx

4294967295 in place of -1
  mov eax, -1, not mov rax, -1
```

A loop that looks at every item also passes these tests, because they only check the answer. To see how many looks yours takes, put a breakpoint on the compare with the list and debug with 3 634. That is the last of 13 items, and you should stop there four times.
