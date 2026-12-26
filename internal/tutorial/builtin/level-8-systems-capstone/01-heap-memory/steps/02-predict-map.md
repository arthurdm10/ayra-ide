Click Open explore.s above (or switch to its tab) and keep explore.s as the active tab. It asks for 100 bytes.

Linux divides memory into pages of 4096 bytes and hands out whole pages. Press F5, then F10 until the syscall tagged @map, and answer the first question.

You get the rest of the page too, so writing just past the 100 bytes does not crash. Do not count on it.

The second question is about the line tagged @fresh, which reads from the block before anything was stored there. Room on the stack holds old values. This memory comes from Linux, and another program may have used it a moment ago.

The program then gives the block back and calls mmap again, for 0 bytes. Linux refuses that. Answer the third question on the line tagged @map-nothing. You need the number of the error for it, and the hints have that.
