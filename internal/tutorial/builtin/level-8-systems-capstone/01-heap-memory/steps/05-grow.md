The list starts with room for one number. When it is full, main calls grow, which moves it to a new place with room for twice as many. For now grow gets the new memory and leaves the old numbers behind. Stop the debugger if it is still paused, run the program and type 12: only the last lines have the right number in front.

```c
long *grow(long *old,
           long count) {
    long *new;
    new = malloc(count * 16);
    if (new == 0)
        return 0;
    long i;
    for (i = 0; i < count; i++)
        new[i] = old[i];
    free(old);
    return new;
}
```

Start with the stack. grow pushes two registers before it calls malloc. Fix that at both ends of the function. Then set a breakpoint with F9 on the line tagged @grow-malloc, press F5 twice and type 12. The last hex digit of rsp should be 0.

Press Stop and write the copy and the free at the line tagged @copy. The old list is in rbx, the count in r12 and the new list in rax. free may change rax, so keep the new address somewhere safe.

Press Run and type 12. You should get ten numbers with their totals, from 12 12 to 1 67. Try 159487 too, which reaches numbers that need more than 32 bits. If only the large ones are wrong, the copy moved 4 bytes instead of 8.

Two other mistakes have no fixed symptom. Reading the old list after free, or using rax after free as if it still held the new address, can give garbage, an "out of memory" that is not true, or a crash. What you see depends on the version of the C library.

If you leave out free, the output is still right. The program only holds on to memory it cannot use any more, which is called a leak. A program that runs for days can run out of memory that way, and Run Tests will not notice it here.

When the output is right, press Run Tests.

What you learned: mmap hands out whole pages of zeros and takes its fourth argument in r10, and malloc hands out smaller pieces that can hold old values. mmap reports a failure with a negative number and malloc with 0. Give back what you asked for, once, and only after its last use.
