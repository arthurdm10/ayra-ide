Press Run Tests. The five strands are an empty line, G, GGGGGGG, one with 70 letters, and AGXXACT, which is not DNA.

For GGGGGGG, compare your output with these:

```text
0 0 7 0       correct
99 99 106 99  not set to 0
458752 0 0 0  index not times 8
-1 -1 -1 -1   zero not checked
```

458752 is 7 * 65536. Without the scale of 8, the counter for G starts at byte 2 of the array, which is inside the counter for A.

-1 for every line, even the empty one, means your loop reads the zero at the end as a wrong letter. Check for it before the four letters.

Now AGXXACT:

```text
-1 -1 -1 -1  correct
2 1 1 1      X was ignored
-1 0 1 0     only A set to -1
```

If you get 4294967295 four times, the -1 was stored with {{gas:dword ptr}}{{nasm:dword}}. That fills only the lower half of each counter, and the upper half is still 0.

A test that stops after about five seconds has a loop that never moves on. Look for the line that adds 1 to rdi.
